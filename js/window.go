// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"

	"github.com/go-webengine/engine/internal/jsvm"

	"github.com/go-webengine/engine/css"
	"github.com/go-webengine/engine/dom"
)

// install wires the whole DOM/BOM surface onto the global scope.
func (b *binder) install() {
	g := b.vm.GlobalObject()
	// Date reads the page's clock, as performance.now() does.
	b.vm.SetTimeSource(b.now)
	b.trackRejections()
	b.installModuleLoader()
	// Build the DOM/BOM interface constructor hierarchy first, so installDocument
	// and every wrap() can stamp nodes with the right interface prototype.
	b.installInterfaces(g)
	doc := b.installDocument()
	g.Set("document", doc)

	// window/self/globalThis/top/parent/frames all alias the global object.
	for _, name := range []string{"window", "self", "globalThis", "top", "parent", "frames"} {
		g.Set(name, g)
	}
	b.accessor(g, "length", func() jsvm.Value { return b.vm.ToValue(0) }, nil)
	b.accessor(g, "closed", func() jsvm.Value { return b.vm.ToValue(false) }, nil)
	b.accessor(g, "name", func() jsvm.Value { return b.vm.ToValue("") }, nil)
	g.Set("innerWidth", b.opt.ViewportWidth)
	g.Set("innerHeight", b.opt.ViewportHeight)
	g.Set("outerWidth", b.opt.ViewportWidth)
	g.Set("outerHeight", b.opt.ViewportHeight)
	g.Set("devicePixelRatio", b.dpr())
	g.Set("scrollX", 0)
	g.Set("scrollY", 0)
	g.Set("pageXOffset", 0)
	g.Set("pageYOffset", 0)

	// window.location and document.location must be the SAME object (HTML
	// Standard — Document.location returns the browsing context's Location),
	// not two independently-constructed ones: newLocation()'s own assign()/
	// replace() closures mutate only the one object instance they were built
	// around, so calling it twice would let window.location.href silently
	// go stale after a script's document.location.assign(...) (or the
	// reverse) — confirmed live: Cloudflare's own web-analytics beacon
	// (served on an enormous share of real sites, found via
	// lab.ishadeed.com's own third-party script, round 198) reads
	// `document.location.href` directly and threw a TypeError reading
	// `.href` off `undefined`, since `document` never had a `location` at
	// all before this.
	loc := b.newLocation()
	g.Set("location", loc)
	doc.Set("location", loc)
	g.Set("navigator", b.newNavigator())
	g.Set("console", b.newConsole())
	g.Set("history", b.newHistory())
	g.Set("screen", b.newScreen())
	g.Set("performance", b.newPerformance())
	g.Set("localStorage", b.newStorage("local"))
	g.Set("sessionStorage", b.newStorage("session"))

	b.installTimers(g)
	b.installEventTargets(g)
	b.installStubs(g)
	b.installConstructors(g)
	b.installNet(g)
	b.installCrypto(g)
	b.installEncoding(g)
	b.installURLSearchParams(g)
	b.installIntl(g)
	// Worker (HTML Standard §10.2.6): a second, independent binder+jsvm.Runtime
	// on its own goroutine — see worker.go's own doc comment for the full
	// cross-VM postMessage design (one Runtime per goroutine, never
	// passing object values between runtimes).
	g.Set("Worker", func(call jsvm.ConstructorCall) *jsvm.Object { return b.newWorker(call) })
	// crossOriginIsolated + SharedArrayBuffer + Atomics (HTML Standard
	// §10.2.4 + ECMA-262's own Atomics namespace): cross-VM shared memory
	// for Worker's own postMessage boundary — see atomics.go's own doc
	// comments for the full design. Gated on Options.CrossOriginIsolated
	// (computed from the real Cross-Origin-Opener-Policy/
	// Cross-Origin-Embedder-Policy response headers — see
	// engine.Document.CrossOriginIsolated's own doc comment), matching a
	// real browser exactly rather than this engine's own earlier,
	// corrected draft that reported it unconditionally true: confirmed by
	// go-wasmcontainers that a test lane sitting beside real browsers must
	// deny SAB on a page missing these headers too, or it is a false green.
	g.Set("crossOriginIsolated", b.opt.CrossOriginIsolated)
	if b.opt.CrossOriginIsolated {
		b.installSharedArrayBuffer(g)
		b.installAtomics(g)
	}
	// navigator.gpu + GPUBufferUsage/GPUMapMode/GPUShaderStage (WebGPU): see
	// Options.EnableWebGPU's own doc comment for why this is opt-in rather
	// than on by default like a real browser.
	if b.opt.EnableWebGPU {
		g.Set("GPUShaderStage", b.newGPUShaderStage())
		g.Set("GPUBufferUsage", b.newGPUBufferUsage())
		g.Set("GPUMapMode", b.newGPUMapMode())
		g.Set("GPUTextureUsage", b.newGPUTextureUsage())
	}
	// __webengineDone(value) — opt-in (Options.EnableDoneSignal), installed
	// as a global only when set, so a caller not using this feature sees no
	// behaviour change at all (not even an extra global name). Lets a
	// page's own async test/automation code end the settle loop (see
	// Session.Done, settle()'s own loop in settle_scripts.go) as soon as
	// its work is actually finished, instead of running every pass out to
	// the pass cap or the wall-clock budget — the automation need
	// go-wasmcontainers' own roadmap flagged: "a render can wait for the
	// page to post 'done'." The existing JSTimeout/deadman budget is
	// unchanged either way: a page that never calls this still gets exactly
	// today's behaviour, bounded exactly as before.
	if b.opt.EnableDoneSignal {
		g.Set("__webengineDone", func(call jsvm.FunctionCall) jsvm.Value {
			if !b.pageDone {
				b.pageDone = true
				b.pageDoneResult = call.Argument(0)
			}
			return jsvm.Undefined()
		})
	}
}

// installTimers wires setTimeout/setInterval/rAF etc. onto g, all of which queue
// their callback for the bounded drain pass. setInterval genuinely repeats
// (drainTimers' own doc comment covers the real wall-clock pacing that needs);
// clearTimeout/clearInterval genuinely cancel by id — see cancelTimer.
func (b *binder) installTimers(g *jsvm.Object) {
	// queue honours the caller's requested delay (defaulting to 0, clamped to
	// non-negative) as an ordering hint for drainTimers — see its own doc
	// comment for why delay order, not just enqueue order, matters. The id it
	// returns is ALWAYS allocated, even for a non-function v (matching a real
	// browser: setTimeout(undefined) still returns a usable, if useless, id)
	// — but only stored on the job itself (so clearTimeout/clearInterval can
	// find it again) when v was actually callable.
	queue := func(v, delayArg jsvm.Value, repeat bool) jsvm.Value {
		b.nextID++
		id := b.nextID
		if fn, ok := jsvm.AssertFunction(v); ok {
			delay := numOr(delayArg, 0)
			if delay < 0 {
				delay = 0
			}
			job := timerJob{id: id, fn: fn, self: jsvm.Undefined(), delay: delay, repeat: repeat}
			// Options.RealTimeTimers (its own doc comment has the full
			// rationale): gate even this FIRST firing by the real delay,
			// not just "next opportunity" — off by default, so an ordinary
			// bounded render's existing behaviour is exactly unchanged.
			if b.opt.RealTimeTimers {
				job.readyAt = time.Now().Add(time.Duration(delay) * time.Millisecond)
			} else if !repeat && delay > 0 {
				// It runs before its time, and the clock goes with it: see
				// binder.clockAhead. An interval is paced by the real
				// clock, so needs none of it.
				job.due = b.now().Add(time.Duration(min(delay, math.MaxInt32)) * time.Millisecond)
			}
			b.jobs = append(b.jobs, job)
		}
		return b.vm.ToValue(id)
	}
	g.Set("setTimeout", func(call jsvm.FunctionCall) jsvm.Value { return queue(call.Argument(0), call.Argument(1), false) })
	g.Set("setInterval", func(call jsvm.FunctionCall) jsvm.Value { return queue(call.Argument(0), call.Argument(1), true) })
	g.Set("requestAnimationFrame", func(call jsvm.FunctionCall) jsvm.Value { return queue(call.Argument(0), jsvm.Undefined(), false) })
	g.Set("requestIdleCallback", func(call jsvm.FunctionCall) jsvm.Value { return queue(call.Argument(0), jsvm.Undefined(), false) })
	g.Set("queueMicrotask", func(call jsvm.FunctionCall) jsvm.Value { return queue(call.Argument(0), jsvm.Undefined(), false) })
	g.Set("setImmediate", func(call jsvm.FunctionCall) jsvm.Value { return queue(call.Argument(0), jsvm.Undefined(), false) })
	for _, name := range []string{"clearTimeout", "clearInterval"} {
		g.Set(name, func(call jsvm.FunctionCall) jsvm.Value {
			b.cancelTimer(call.Argument(0).ToInteger())
			return jsvm.Undefined()
		})
	}
	noop := func(jsvm.FunctionCall) jsvm.Value { return jsvm.Undefined() }
	for _, name := range []string{"cancelAnimationFrame", "cancelIdleCallback"} {
		g.Set(name, noop)
	}
}

// cancelTimer implements clearTimeout/clearInterval: removes a still-pending
// job with this id from the queue, AND records the id as cancelled so a
// setInterval job currently mid-callback (already removed from b.jobs,
// about to re-queue itself in drainTimers — see its own doc comment) does
// not come back after this call, matching a real `clearInterval` called
// from within the interval's own callback.
func (b *binder) cancelTimer(id int64) {
	if b.cancelledTimers == nil {
		b.cancelledTimers = map[int64]bool{}
	}
	b.cancelledTimers[id] = true
	for i, j := range b.jobs {
		if j.id == id {
			b.jobs = append(b.jobs[:i], b.jobs[i+1:]...)
			return
		}
	}
}

// installEventTargets wires window-level event methods onto g.
func (b *binder) installEventTargets(g *jsvm.Object) {
	g.Set("addEventListener", func(call jsvm.FunctionCall) jsvm.Value {
		opts, _ := call.Argument(2).(*jsvm.Object)
		b.addListener(b.windowNode, call.Argument(0).String(), call.Argument(1), optBool(opts, "once"))
		return jsvm.Undefined()
	})
	g.Set("removeEventListener", func(call jsvm.FunctionCall) jsvm.Value {
		b.removeListener(b.windowNode, call.Argument(0).String(), call.Argument(1))
		return jsvm.Undefined()
	})
	g.Set("dispatchEvent", func(call jsvm.FunctionCall) jsvm.Value {
		b.dispatch(b.windowNode, eventType(call.Argument(0)), call.Argument(0))
		return b.vm.ToValue(true)
	})
}

// installStubs wires the harmless no-op / best-effort surface that hydration code
// probes: scrolling, dialogs, fetch, media queries, computed style, storage-less
// APIs. Present-but-inert beats absent-and-throwing.
func (b *binder) installStubs(g *jsvm.Object) {
	noop := func(jsvm.FunctionCall) jsvm.Value { return jsvm.Undefined() }
	nf := b.vm.NewObject()
	for name, v := range map[string]int{"FILTER_ACCEPT": 1, "FILTER_REJECT": 2, "FILTER_SKIP": 3, "SHOW_ALL": 0xFFFFFFFF,
		"SHOW_ELEMENT": 1, "SHOW_TEXT": 4, "SHOW_COMMENT": 128, "SHOW_DOCUMENT": 256, "SHOW_DOCUMENT_FRAGMENT": 1024} {
		nf.Set(name, v)
	}
	g.Set("NodeFilter", nf)
	// CSS.escape (CSSOM §2.1) and a CSS.supports that knows nothing.
	cssNS := b.vm.NewObject()
	cssNS.Set("escape", func(call jsvm.FunctionCall) jsvm.Value {
		return b.vm.ToValue(cssEscapeIdent(call.Argument(0).String()))
	})
	cssNS.Set("supports", func(jsvm.FunctionCall) jsvm.Value { return b.vm.ToValue(false) })
	g.Set("CSS", cssNS)
	for _, name := range []string{"scrollTo", "scroll", "scrollBy", "focus", "blur", "moveTo", "resizeTo", "print", "close", "stop"} {
		g.Set(name, noop)
	}
	// window.postMessage (HTML Standard §9.4.3) did not exist as a global at
	// all — confirmed live (round 201) via Google's own widely-deployed
	// reCAPTCHA script (gstatic.com/recaptcha/...), which calls it
	// unconditionally at load and threw "ReferenceError: postMessage is not
	// defined", the same whole-script-abort shape round 50's missing
	// customElements had. A real cross-window message delivery has nowhere
	// to go in this engine's single-document model (window/self/top/parent
	// already all alias the one global object — see the loop above this
	// function's own doc comment), so this is the same best-effort,
	// state-only treatment window.location.assign()/.reload() already have:
	// stop the crash, do not simulate real delivery no confirmed trigger
	// needs. (A page's own same-window self-messaging via a real
	// MessageChannel port's postMessage is unaffected — see wirePort in
	// net.go, which already delivers for real.)
	g.Set("postMessage", noop)
	g.Set("reportError", b.reportError)
	g.Set("alert", noop)
	g.Set("confirm", func(jsvm.FunctionCall) jsvm.Value { return b.vm.ToValue(false) })
	g.Set("prompt", func(jsvm.FunctionCall) jsvm.Value { return jsvm.Null() })
	g.Set("open", func(jsvm.FunctionCall) jsvm.Value { return jsvm.Null() })
	g.Set("getComputedStyle", func(call jsvm.FunctionCall) jsvm.Value {
		if n := b.node(call.Argument(0)); n != nil {
			return b.newComputedStyle(n)
		}
		return b.vm.NewObject()
	})
	g.Set("matchMedia", func(call jsvm.FunctionCall) jsvm.Value {
		return b.newMediaQueryList(call.Argument(0).String())
	})
	g.Set("getSelection", func(jsvm.FunctionCall) jsvm.Value { return jsvm.Null() })
	// fetch and XMLHttpRequest are the real, e.Client-backed implementations
	// installed by installNet (see net.go).
	g.Set("customElements", b.newCustomElementRegistry())
	b.installClasslessStorageAPIs(g)
	g.Set("WebAssembly", b.newWebAssembly())
}

// reportError is the global of that name (HTML Standard, "report an
// exception"): a script hands over an exception it caught, to be reported as
// an uncaught one would be. It fires a cancelable "error" event on the
// window, with the exception as its error, and logs the exception unless a
// listener cancelled the event.
//
// A bundle that isolates its own parts with try/catch reports what it caught
// this way, so without the global the report itself threw a ReferenceError
// that nothing caught: GitHub's custom element definitions all go through
// one such wrapper, and its absence ended every one of the page's module
// scripts at their first definition.
func (b *binder) reportError(call jsvm.FunctionCall) jsvm.Value {
	thrown := call.Argument(0)
	ev := b.newEvent("error")
	ev.Set("cancelable", true)
	ev.Set("error", thrown)
	ev.Set("message", describeThrown(thrown))
	ev.Set("filename", "")
	ev.Set("lineno", 0)
	ev.Set("colno", 0)
	b.dispatch(b.windowNode, "error", ev)
	if prevented := ev.Get("defaultPrevented"); prevented == nil || !prevented.ToBoolean() {
		b.logf("reported error: %s", describeThrown(thrown))
	}
	return jsvm.Undefined()
}

// describeThrown is a thrown value as a log line has it: an Error's stack,
// which names the error and where it was thrown, and any other value as a
// string.
func describeThrown(v jsvm.Value) string {
	if v == nil {
		return "undefined"
	}
	if o, ok := v.(*jsvm.Object); ok {
		if stack := o.Get("stack"); stack != nil && !jsvm.IsUndefined(stack) && !jsvm.IsNull(stack) {
			if s := strings.TrimSpace(stack.String()); s != "" {
				return s
			}
		}
	}
	return v.String()
}

// describeError is an error as a log line wants it: for an exception a
// script threw, with where it was thrown.
func describeError(err error) string {
	var ex *jsvm.Exception
	if errors.As(err, &ex) {
		return strings.TrimSpace(ex.String())
	}
	return err.Error()
}

// installClasslessStorageAPIs wires atob/btoa and structuredClone.
func (b *binder) installClasslessStorageAPIs(g *jsvm.Object) {
	g.Set("structuredClone", func(call jsvm.FunctionCall) jsvm.Value { return call.Argument(0) })
	g.Set("btoa", func(call jsvm.FunctionCall) jsvm.Value {
		// btoa encodes a binary string (each char a byte) to base64.
		// Each character is one byte; a character above U+00FF is an error.
		in := []rune(call.Argument(0).String())
		buf := make([]byte, len(in))
		for i, c := range in {
			if c > 0xFF {
				panic(b.vm.NewTypeError("btoa: character out of range"))
			}
			buf[i] = byte(c)
		}
		return b.vm.ToValue(base64.StdEncoding.EncodeToString(buf))
	})
	g.Set("atob", func(call jsvm.FunctionCall) jsvm.Value {
		s := strings.TrimSpace(call.Argument(0).String())
		dec, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			// Fall back to raw-std (no padding) as browsers are lenient.
			if dec2, err2 := base64.RawStdEncoding.DecodeString(strings.TrimRight(s, "=")); err2 == nil {
				dec = dec2
			} else {
				panic(b.vm.NewTypeError("Failed to decode base64"))
			}
		}
		// atob returns a binary string: each byte becomes one char.
		out := make([]rune, len(dec))
		for i, c := range dec {
			out[i] = rune(c)
		}
		return b.vm.ToValue(string(out))
	})
}

// newLocation builds window.location from the page URL. assign()/replace()
// update the location's own href/component fields and the binder's PageURL
// (resolving the target against the current href) so scripts that navigate via
// location see a consistent, updated location — the best-effort stand-in for a
// real navigation, which this single-document settle does not perform.
func (b *binder) newLocation() jsvm.Value {
	o := b.vm.NewObject()
	b.setLocationFields(o, b.opt.PageURL)
	navigate := func(call jsvm.FunctionCall) jsvm.Value {
		target := call.Argument(0).String()
		if abs, ok := resolveURL(b.opt.PageURL, target); ok {
			b.opt.PageURL = abs
			b.setLocationFields(o, abs)
		}
		return jsvm.Undefined()
	}
	o.Set("assign", navigate)
	o.Set("replace", navigate)
	// reload(): a real navigation this single-document settle does not
	// perform, EXCEPT for the one case a registered ServiceWorker's own
	// "fetch" listener can genuinely observe and act on — see
	// dispatchReloadFetchEvent (serviceworker.go), which is exactly the
	// coi-serviceworker polyfill's own mechanism (register, then
	// location.reload() once active, so its fetch handler can inject
	// COOP/COEP on the reloaded navigation). No SW registered, or its
	// listener does not intercept: unchanged no-op, same as before.
	o.Set("reload", func(jsvm.FunctionCall) jsvm.Value {
		b.dispatchReloadFetchEvent()
		return jsvm.Undefined()
	})
	o.Set("toString", func(jsvm.FunctionCall) jsvm.Value { return b.vm.ToValue(b.opt.PageURL) })
	return o
}

// setLocationFields (re)populates the URL-component data properties of a
// location object from a URL string.
func (b *binder) setLocationFields(o *jsvm.Object, raw string) {
	u, err := url.Parse(raw)
	if err != nil || u == nil {
		u = &url.URL{}
	}
	o.Set("href", raw)
	o.Set("protocol", withColon(u.Scheme))
	o.Set("host", u.Host)
	o.Set("hostname", u.Hostname())
	o.Set("port", u.Port())
	o.Set("pathname", pathOr(u.Path))
	o.Set("search", withPrefix("?", u.RawQuery))
	o.Set("hash", withPrefix("#", u.Fragment))
	o.Set("origin", origin(u))
}

func (b *binder) newNavigator() jsvm.Value {
	o := b.vm.NewObject()
	ua := b.opt.UserAgent
	o.Set("userAgent", ua)
	o.Set("appVersion", ua)
	o.Set("appName", "Netscape")
	o.Set("appCodeName", "Mozilla")
	o.Set("platform", "")
	o.Set("vendor", "")
	o.Set("product", "Gecko")
	o.Set("language", "en-US")
	o.Set("languages", b.vm.NewArray("en-US", "en"))
	o.Set("onLine", true)
	o.Set("cookieEnabled", true)
	o.Set("doNotTrack", jsvm.Null())
	o.Set("hardwareConcurrency", 1)
	o.Set("maxTouchPoints", 0)
	o.Set("javaEnabled", func(jsvm.FunctionCall) jsvm.Value { return b.vm.ToValue(false) })
	o.Set("sendBeacon", func(jsvm.FunctionCall) jsvm.Value { return b.vm.ToValue(false) })
	o.Set("storage", b.newStorageManager())
	// serviceWorker (Service Workers §6, navigator.serviceWorker): see
	// serviceworker.go — unconditionally present, same as Worker, not gated
	// by a new Options field.
	o.Set("serviceWorker", b.newServiceWorkerContainer())
	if b.opt.EnableWebGPU {
		o.Set("gpu", b.newGPU())
	}
	return o
}

func (b *binder) newConsole() jsvm.Value {
	o := b.vm.NewObject()
	mk := func(level string) func(jsvm.FunctionCall) jsvm.Value {
		return func(call jsvm.FunctionCall) jsvm.Value {
			if b.opt.Log != nil {
				parts := make([]string, len(call.Arguments))
				for i, a := range call.Arguments {
					parts[i] = b.consoleArg(a)
				}
				b.emitLog(level + ": " + strings.Join(parts, " "))
			}
			return jsvm.Undefined()
		}
	}
	for _, level := range []string{"log", "warn", "error", "info", "debug", "trace"} {
		o.Set(level, mk(level))
	}
	noop := func(jsvm.FunctionCall) jsvm.Value { return jsvm.Undefined() }
	for _, name := range []string{"group", "groupEnd", "groupCollapsed", "table", "dir", "assert", "count", "time", "timeEnd", "clear"} {
		o.Set(name, noop)
	}
	return o
}

// consoleArg formats one console.* argument. For an error-like object (has both
// a message and a stack) it appends the stack, so a framework that logs a caught
// error via console.error surfaces the throw site in JSLog instead of just the
// message — the difference between a debuggable and an opaque hydration failure.
func (b *binder) consoleArg(a jsvm.Value) string {
	if obj, ok := a.(*jsvm.Object); ok {
		msg := obj.Get("message")
		stk := obj.Get("stack")
		if msg != nil && !jsvm.IsUndefined(msg) && stk != nil && !jsvm.IsUndefined(stk) {
			if s := stk.String(); s != "" {
				return s
			}
		}
	}
	return a.String()
}

func (b *binder) newHistory() jsvm.Value {
	o := b.vm.NewObject()
	o.Set("length", 1)
	o.Set("state", jsvm.Null())
	o.Set("scrollRestoration", "auto")
	noop := func(jsvm.FunctionCall) jsvm.Value { return jsvm.Undefined() }
	for _, name := range []string{"pushState", "replaceState", "back", "forward", "go"} {
		o.Set(name, noop)
	}
	return o
}

func (b *binder) newScreen() jsvm.Value {
	o := b.vm.NewObject()
	o.Set("width", b.opt.ViewportWidth)
	o.Set("height", b.opt.ViewportHeight)
	o.Set("availWidth", b.opt.ViewportWidth)
	o.Set("availHeight", b.opt.ViewportHeight)
	o.Set("colorDepth", 24)
	o.Set("pixelDepth", 24)
	o.Set("orientation", b.vm.NewObject())
	return o
}

// newPerformance builds window.performance (or a Worker's own, per
// installWorkerGlobals — the HTML/HR-Time spec gives each global object
// its own Performance interface, timeOrigin included). `now()` is REAL
// wall-clock elapsed time since b.timeOrigin (the binder's own creation
// instant), not the always-0 stub this used to be — confirmed directly
// needed by go-wasmcontainers: a Go-compiled guest's own wasm_exec.js
// uses performance.now() for its monotonic clock (runtime.nanotime1), so
// time.Since/timers inside the guest never advanced at all under the old
// stub, however long the guest actually ran.
func (b *binder) newPerformance() jsvm.Value {
	o := b.vm.NewObject()
	o.Set("now", func(jsvm.FunctionCall) jsvm.Value {
		return b.vm.ToValue(float64(b.now().Sub(b.timeOrigin)) / float64(time.Millisecond))
	})
	// timeOrigin is itself a DOMHighResTimeStamp: milliseconds since the
	// Unix epoch, per spec — not the zero stub this used to be either.
	o.Set("timeOrigin", float64(b.timeOrigin.UnixNano())/float64(time.Millisecond))
	o.Set("getEntriesByType", func(jsvm.FunctionCall) jsvm.Value { return b.vm.NewArray() })
	o.Set("getEntriesByName", func(jsvm.FunctionCall) jsvm.Value { return b.vm.NewArray() })
	o.Set("getEntries", func(jsvm.FunctionCall) jsvm.Value { return b.vm.NewArray() })
	noop := func(jsvm.FunctionCall) jsvm.Value { return jsvm.Undefined() }
	for _, name := range []string{"mark", "measure", "clearMarks", "clearMeasures"} {
		o.Set(name, noop)
	}
	return o
}

// mediaQueryMatches evaluates a window.matchMedia() query. It mirrors the CSS
// cascade (css.MediaAppliesTo) so scripts and stylesheets agree on the
// environment:
//   - prefers-color-scheme → Options.PreferredColorScheme ("" and "dark" are
//     true, "light" false — "" is this engine's original fixed preference,
//     which the reference headless Chromium's dark appearance also matches).
//   - prefers-reduced-motion / prefers-contrast → the no-preference default
//     (false), matching a default browser (css.MediaAppliesTo has no opinion
//     on these, so they are handled here instead).
//   - min-width / max-width → evaluated against the real viewport width.
//   - anything else → true (optimistic), matching the CSS media evaluation.
//
// This is what lets a class-strategy dark-theme site (react.dev calls
// matchMedia('(prefers-color-scheme: dark)') and adds `dark` to <html>) resolve
// to the same theme the Chrome reference renders by default.
func (b *binder) mediaQueryMatches(q string) bool {
	lq := strings.ToLower(q)
	if strings.Contains(lq, "prefers-reduced-motion") ||
		strings.Contains(lq, "prefers-contrast") ||
		strings.Contains(lq, "prefers-reduced-data") {
		return strings.Contains(lq, "no-preference")
	}
	return css.MediaAppliesTo(q, css.Media{Width: float64(b.opt.ViewportWidth), Scale: b.dpr(), ColorScheme: b.opt.PreferredColorScheme})
}

// dpr is the page's device pixel ratio: Options.DevicePixelRatio, with 0
// (unset) meaning 1 — CSSOM View's answer when no output device says
// otherwise.
func (b *binder) dpr() float64 {
	if b.opt.DevicePixelRatio <= 0 {
		return 1
	}
	return b.opt.DevicePixelRatio
}

func (b *binder) newMediaQueryList(q string) jsvm.Value {
	o := b.vm.NewObject()
	o.Set("matches", b.mediaQueryMatches(q))
	o.Set("media", q)
	noop := func(jsvm.FunctionCall) jsvm.Value { return jsvm.Undefined() }
	for _, name := range []string{"addListener", "removeListener", "addEventListener", "removeEventListener", "dispatchEvent"} {
		o.Set(name, noop)
	}
	return o
}

// storageArea is a single Web Storage backing map.
type storageArea struct {
	data  map[string]string
	order []string
}

// newStorage builds a localStorage/sessionStorage object over a backing area.
func (b *binder) newStorage(kind string) jsvm.Value {
	area := b.storage[kind]
	if area == nil {
		area = &storageArea{data: map[string]string{}}
		b.storage[kind] = area
	}
	o := b.vm.NewObject()
	o.Set("getItem", func(call jsvm.FunctionCall) jsvm.Value {
		if v, ok := area.data[call.Argument(0).String()]; ok {
			return b.vm.ToValue(v)
		}
		return jsvm.Null()
	})
	o.Set("setItem", func(call jsvm.FunctionCall) jsvm.Value {
		k := call.Argument(0).String()
		if _, ok := area.data[k]; !ok {
			area.order = append(area.order, k)
		}
		area.data[k] = call.Argument(1).String()
		return jsvm.Undefined()
	})
	o.Set("removeItem", func(call jsvm.FunctionCall) jsvm.Value {
		k := call.Argument(0).String()
		delete(area.data, k)
		for i, o := range area.order {
			if o == k {
				area.order = append(area.order[:i], area.order[i+1:]...)
				break
			}
		}
		return jsvm.Undefined()
	})
	o.Set("clear", func(jsvm.FunctionCall) jsvm.Value {
		area.data = map[string]string{}
		area.order = nil
		return jsvm.Undefined()
	})
	o.Set("key", func(call jsvm.FunctionCall) jsvm.Value {
		i := int(call.Argument(0).ToInteger())
		if i < 0 || i >= len(area.order) {
			return jsvm.Null()
		}
		return b.vm.ToValue(area.order[i])
	})
	b.accessor(o, "length", func() jsvm.Value { return b.vm.ToValue(len(area.order)) }, nil)
	return o
}

// datasetDynObj implements element.dataset over data-* attributes.
type datasetDynObj struct {
	b *binder
	n *dom.Node
}

func (d *datasetDynObj) Get(key string) jsvm.Value {
	if v, ok := d.n.Attribute("data-" + camelToKebab(key)); ok {
		return d.b.vm.ToValue(v)
	}
	return jsvm.Undefined()
}

func (d *datasetDynObj) Set(key string, val jsvm.Value) bool {
	d.b.setAttr(d.n, "data-"+camelToKebab(key), val.String())
	return true
}

func (d *datasetDynObj) Has(key string) bool {
	_, ok := d.n.Attribute("data-" + camelToKebab(key))
	return ok
}

func (d *datasetDynObj) Delete(key string) bool {
	d.b.removeAttr(d.n, "data-"+camelToKebab(key))
	return true
}

func (d *datasetDynObj) Keys() []string {
	var out []string
	for k := range d.n.Attr {
		if strings.HasPrefix(k, "data-") {
			out = append(out, k[len("data-"):])
		}
	}
	return out
}

// --- small URL helpers -------------------------------------------------------

func withColon(scheme string) string {
	if scheme == "" {
		return ""
	}
	return scheme + ":"
}

func withPrefix(prefix, s string) string {
	if s == "" {
		return ""
	}
	return prefix + s
}

func pathOr(p string) string {
	if p == "" {
		return "/"
	}
	return p
}

func origin(u *url.URL) string {
	if u.Scheme == "" || u.Host == "" {
		return "null"
	}
	return u.Scheme + "://" + u.Host
}

// mergeCookie appends a "name=value" set-cookie assignment to the cookie string.
func mergeCookie(existing, assignment string) string {
	pair := assignment
	if i := strings.IndexByte(assignment, ';'); i >= 0 {
		pair = assignment[:i]
	}
	pair = strings.TrimSpace(pair)
	if pair == "" {
		return existing
	}
	if existing == "" {
		return pair
	}
	return existing + "; " + pair
}

// cssEscapeIdent serializes s as a CSS identifier (CSSOM §2.1).
func cssEscapeIdent(s string) string {
	var sb strings.Builder
	rs := []rune(s)
	for i, c := range rs {
		digit := c >= '0' && c <= '9'
		switch {
		case c == 0:
			sb.WriteRune(0xFFFD)
		case c < 0x20 || c == 0x7F, digit && (i == 0 || i == 1 && rs[0] == '-'):
			fmt.Fprintf(&sb, "\\%x ", c)
		case c == '-' && i == 0 && len(rs) == 1:
			sb.WriteString("\\-")
		case c >= 0x80 || c == '-' || c == '_' || digit || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
			sb.WriteRune(c)
		default:
			sb.WriteByte('\\')
			sb.WriteRune(c)
		}
	}
	return sb.String()
}
