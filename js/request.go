// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"strings"
	"time"

	"github.com/go-webengine/engine/internal/jsvm"
)

// Request and AbortSignal (Fetch Standard, "Request class"; DOM Standard,
// "Interface AbortSignal").
//
// A script does not only hand these to fetch(): it makes them to describe a
// request to its own code, and reads them back. React Router makes a Request
// for every navigation, the first one of a page included, gives it to the
// routes' loaders and asks request.signal.aborted between each step. A
// Request that had a url and a method and nothing else ended that first
// navigation, and with it every fetch the page's routes make for their data.
//
// What a Request has here is what a script reads of it: where it goes, how,
// with which headers and body, and the signal that tells whether it was
// given up. A fetch here is done by the time fetch() returns, so a signal
// stops a request only when it is aborted before the request is made; it
// always tells the script's own code, which is what listens to it.

// abortSignal is the state of one AbortSignal.
type abortSignal struct {
	obj       *jsvm.Object
	listeners []abortListener
}

// abortListener is a listener for "abort" on a signal.
type abortListener struct {
	handler jsvm.Value
	once    bool
}

// newAbortSignal builds an AbortSignal and the function that aborts it with
// a reason, which does nothing once the signal is aborted.
func (b *binder) newAbortSignal() (*jsvm.Object, func(reason jsvm.Value)) {
	o := b.vm.NewObject()
	if p := b.protos["AbortSignal"]; p != nil {
		_ = o.SetPrototype(p)
	}
	s := &abortSignal{obj: o}
	o.Set("aborted", false)
	o.Set("reason", jsvm.Undefined())
	o.Set("onabort", jsvm.Null())
	o.Set("addEventListener", func(call jsvm.FunctionCall) jsvm.Value {
		if call.Argument(0).String() != "abort" || b.handlerFunc(call.Argument(1)) == nil {
			return jsvm.Undefined()
		}
		for _, l := range s.listeners {
			if l.handler.SameAs(call.Argument(1)) {
				return jsvm.Undefined()
			}
		}
		opts, _ := call.Argument(2).(*jsvm.Object)
		s.listeners = append(s.listeners, abortListener{handler: call.Argument(1), once: optBool(opts, "once")})
		return jsvm.Undefined()
	})
	o.Set("removeEventListener", func(call jsvm.FunctionCall) jsvm.Value {
		if call.Argument(0).String() != "abort" {
			return jsvm.Undefined()
		}
		for i, l := range s.listeners {
			if l.handler.SameAs(call.Argument(1)) {
				s.listeners = append(s.listeners[:i:i], s.listeners[i+1:]...)
				break
			}
		}
		return jsvm.Undefined()
	})
	o.Set("dispatchEvent", func(call jsvm.FunctionCall) jsvm.Value {
		if eventType(call.Argument(0)) == "abort" {
			b.fireAbort(s, call.Argument(0))
		}
		return b.vm.ToValue(true)
	})
	o.Set("throwIfAborted", func(jsvm.FunctionCall) jsvm.Value {
		if o.Get("aborted").ToBoolean() {
			panic(o.Get("reason")) // a Value a binding panics with is thrown
		}
		return jsvm.Undefined()
	})
	abort := func(reason jsvm.Value) {
		if o.Get("aborted").ToBoolean() {
			return
		}
		if reason == nil || jsvm.IsUndefined(reason) {
			reason = b.domException("AbortError", "signal is aborted without reason")
		}
		o.Set("aborted", true)
		o.Set("reason", reason)
		ev := b.newEvent("abort")
		ev.Set("target", o)
		ev.Set("currentTarget", o)
		b.fireAbort(s, ev)
	}
	return o, abort
}

// fireAbort calls a signal's onabort and then its listeners with ev.
func (b *binder) fireAbort(s *abortSignal, ev jsvm.Value) {
	if fn := b.handlerFunc(s.obj.Get("onabort")); fn != nil {
		b.callSafely(fn, s.obj, ev)
	}
	for _, l := range append([]abortListener(nil), s.listeners...) {
		if l.once {
			for i, cur := range s.listeners {
				if cur.handler.SameAs(l.handler) {
					s.listeners = append(s.listeners[:i:i], s.listeners[i+1:]...)
					break
				}
			}
		}
		if fn := b.handlerFunc(l.handler); fn != nil {
			this := jsvm.Value(s.obj)
			if _, isFn := jsvm.AssertFunction(l.handler); !isFn {
				this = l.handler
			}
			b.callSafely(fn, this, ev)
		}
	}
}

// newAbortController builds an AbortController.
func (b *binder) newAbortController() *jsvm.Object {
	ctrl := b.vm.NewObject()
	if p := b.protos["AbortController"]; p != nil {
		_ = ctrl.SetPrototype(p)
	}
	signal, abort := b.newAbortSignal()
	ctrl.Set("signal", signal)
	ctrl.Set("abort", func(call jsvm.FunctionCall) jsvm.Value {
		abort(call.Argument(0))
		return jsvm.Undefined()
	})
	return ctrl
}

// installAbortSignalStatics gives the AbortSignal constructor abort(),
// timeout() and any(), which make a signal with no controller.
func (b *binder) installAbortSignalStatics(g *jsvm.Object) {
	ctor := b.ctorOf(g, "AbortSignal")
	if ctor == nil {
		return
	}
	ctor.Set("abort", func(call jsvm.FunctionCall) jsvm.Value {
		signal, abort := b.newAbortSignal()
		abort(call.Argument(0))
		return signal
	})
	// timeout(): the signal aborts when a timer of that delay runs, which
	// here is as soon as the queue gets to it (see binder.clockAhead).
	ctor.Set("timeout", func(call jsvm.FunctionCall) jsvm.Value {
		signal, abort := b.newAbortSignal()
		delay := max(call.Argument(0).ToInteger(), 0)
		fire := func(jsvm.FunctionCall) jsvm.Value {
			abort(b.domException("TimeoutError", "signal timed out"))
			return jsvm.Undefined()
		}
		if fn, ok := jsvm.AssertFunction(b.vm.ToValue(fire)); ok {
			b.nextID++
			job := timerJob{id: b.nextID, fn: fn, self: jsvm.Undefined(), delay: delay}
			if b.opt.RealTimeTimers {
				job.readyAt = time.Now().Add(time.Duration(delay) * time.Millisecond)
			}
			b.jobs = append(b.jobs, job)
		}
		return signal
	})
	ctor.Set("any", func(call jsvm.FunctionCall) jsvm.Value {
		signal, abort := b.newAbortSignal()
		b.vm.ForOf(call.Argument(0), func(v jsvm.Value) bool {
			src, ok := v.(*jsvm.Object)
			if !ok {
				return true
			}
			if src.Get("aborted").ToBoolean() {
				abort(src.Get("reason"))
				return false
			}
			if add, ok := jsvm.AssertFunction(src.Get("addEventListener")); ok {
				follow := func(jsvm.FunctionCall) jsvm.Value {
					abort(src.Get("reason"))
					return jsvm.Undefined()
				}
				_, _ = add(src, b.vm.ToValue("abort"), b.vm.ToValue(follow))
			}
			return true
		})
		return signal
	})
}

// requestState is what a Request object was made with.
type requestState struct {
	url     string
	method  string
	headers map[string]string
	body    string
	hasBody bool
	signal  *jsvm.Object
	// The members a script reads back and the engine does nothing with.
	credentials, mode, cache, redirect, referrer, referrerPolicy, integrity string
	keepalive                                                               bool
}

// newRequest is new Request(input, init): input is a URL or another Request,
// whose members are the defaults for what init does not give.
func (b *binder) newRequest(call jsvm.ConstructorCall) *jsvm.Object {
	st := &requestState{
		method: "GET", headers: map[string]string{},
		credentials: "same-origin", mode: "cors", cache: "default", redirect: "follow", referrer: "about:client",
	}
	input := call.Argument(0)
	if obj, ok := input.(*jsvm.Object); ok && b.requests[obj] != nil {
		from := *b.requests[obj]
		from.headers = map[string]string{}
		for k, v := range b.requests[obj].headers {
			from.headers[k] = v
		}
		*st = from
	} else {
		st.url = fetchURL(input)
		if abs, ok := resolveURL(b.opt.PageURL, st.url); ok {
			st.url = abs
		}
	}
	if init, ok := call.Argument(1).(*jsvm.Object); ok {
		if m := init.Get("method"); m != nil && !jsvm.IsUndefined(m) {
			st.method = normalizeMethod(m.String())
		}
		if h := init.Get("headers"); h != nil && !jsvm.IsUndefined(h) && !jsvm.IsNull(h) {
			st.headers = map[string]string{}
			for k, v := range headerMapFromArg(b.vm, h) {
				st.headers[strings.ToLower(k)] = v
			}
		}
		if bd := init.Get("body"); bd != nil && !jsvm.IsUndefined(bd) {
			st.body, st.hasBody = "", false
			if !jsvm.IsNull(bd) {
				st.body, st.hasBody = bd.String(), true
			}
		}
		if sig := init.Get("signal"); sig != nil && !jsvm.IsUndefined(sig) {
			st.signal, _ = sig.(*jsvm.Object)
		}
		for name, field := range map[string]*string{
			"credentials": &st.credentials, "mode": &st.mode, "cache": &st.cache, "redirect": &st.redirect,
			"referrer": &st.referrer, "referrerPolicy": &st.referrerPolicy, "integrity": &st.integrity,
		} {
			if v := init.Get(name); v != nil && !jsvm.IsUndefined(v) {
				*field = v.String()
			}
		}
		if v := init.Get("keepalive"); v != nil && !jsvm.IsUndefined(v) {
			st.keepalive = v.ToBoolean()
		}
	}
	if st.hasBody && (st.method == "GET" || st.method == "HEAD") {
		panic(b.vm.NewTypeError("Failed to construct 'Request': a request with the GET or HEAD method cannot have a body"))
	}
	return b.requestObject(st)
}

// normalizeMethod is a request method as the Fetch Standard normalizes it:
// the methods it knows in upper case, any other as written.
func normalizeMethod(m string) string {
	switch up := strings.ToUpper(m); up {
	case "DELETE", "GET", "HEAD", "OPTIONS", "POST", "PUT":
		return up
	}
	return m
}

// requestObject builds the Request object for st and records it, so that
// fetch() and new Request() given the object find what it stands for.
func (b *binder) requestObject(st *requestState) *jsvm.Object {
	if st.signal == nil {
		st.signal, _ = b.newAbortSignal()
	}
	o := b.vm.NewObject()
	if b.requestProto != nil {
		_ = o.SetPrototype(b.requestProto)
	}
	if b.requests == nil {
		b.requests = map[*jsvm.Object]*requestState{}
	}
	b.requests[o] = st
	o.Set("url", st.url)
	o.Set("method", st.method)
	o.Set("headers", b.newHeaders(st.headers))
	o.Set("signal", st.signal)
	o.Set("credentials", st.credentials)
	o.Set("mode", st.mode)
	o.Set("cache", st.cache)
	o.Set("redirect", st.redirect)
	o.Set("referrer", st.referrer)
	o.Set("referrerPolicy", st.referrerPolicy)
	o.Set("integrity", st.integrity)
	o.Set("keepalive", st.keepalive)
	o.Set("destination", "")
	o.Set("body", jsvm.Null())
	o.Set("bodyUsed", false)
	o.Set("text", func(jsvm.FunctionCall) jsvm.Value { return b.resolved(b.vm.ToValue(st.body)) })
	o.Set("json", func(jsvm.FunctionCall) jsvm.Value {
		v, err := b.jsonParse(st.body)
		if err != nil {
			return b.rejected(b.vm.NewTypeError("invalid json: " + err.Error()))
		}
		return b.resolved(v)
	})
	o.Set("arrayBuffer", func(jsvm.FunctionCall) jsvm.Value {
		return b.resolved(b.vm.ToValue(b.vm.NewArrayBuffer([]byte(st.body))))
	})
	o.Set("clone", func(jsvm.FunctionCall) jsvm.Value {
		c := *st
		c.headers = map[string]string{}
		for k, v := range st.headers {
			c.headers[k] = v
		}
		return b.requestObject(&c)
	})
	return o
}

// fetchRequest returns what fetch(input, init) is to request: input's own
// members when it is a Request, overridden by what init gives, and the
// signal that may already have given the request up.
func (b *binder) fetchRequest(input, init jsvm.Value) (url, method string, headers map[string]string, body string, signal *jsvm.Object) {
	initObj, _ := init.(*jsvm.Object)
	if initObj != nil {
		signal, _ = initObj.Get("signal").(*jsvm.Object)
	}
	var st *requestState
	if obj, ok := input.(*jsvm.Object); ok {
		st = b.requests[obj]
	}
	if st == nil {
		method, headers, body = requestInit(b.vm, init)
		return fetchURL(input), method, headers, body, signal
	}
	url, method, body = st.url, st.method, st.body
	if signal == nil {
		signal = st.signal
	}
	// A script changes a request's headers through its Headers object, so
	// that is where they are read from.
	headers = headerMapFromArg(b.vm, input.(*jsvm.Object).Get("headers"))
	if initObj == nil {
		return
	}
	if m := initObj.Get("method"); m != nil && !jsvm.IsUndefined(m) {
		method = m.String()
	}
	if bd := initObj.Get("body"); bd != nil && !jsvm.IsUndefined(bd) && !jsvm.IsNull(bd) {
		body = bd.String()
	}
	if h := initObj.Get("headers"); h != nil && !jsvm.IsUndefined(h) && !jsvm.IsNull(h) {
		headers = headerMapFromArg(b.vm, h)
	}
	return
}
