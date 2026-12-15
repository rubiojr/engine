// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package jsvm

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCompileAndRun(t *testing.T) {
	r := New()
	if v := run(t, r, "var x = 20; x + 22"); v.ToInteger() != 42 {
		t.Errorf("the script's value is %v", v)
	}
	if v := r.Get("x"); v.ToInteger() != 20 {
		t.Errorf("the global x is %v", v)
	}
	// A program runs in any runtime, any number of times.
	p, err := Compile("https://example.test/counter.js", "globalThis.n = (globalThis.n || 0) + 1; new Error().stack")
	if err != nil {
		t.Fatal(err)
	}
	other := New()
	for _, rt := range []*Runtime{r, other, r} {
		stack, err := rt.RunProgram(p)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(stack.String(), "https://example.test/counter.js:1") {
			t.Errorf("the stack does not name the script: %s", stack)
		}
	}
	if r.Get("n").ToInteger() != 2 || other.Get("n").ToInteger() != 1 {
		t.Errorf("the program ran %v and %v times", r.Get("n"), other.Get("n"))
	}

	var syntax *CompilerSyntaxError
	if _, err := Compile("bad.js", "this is not a script {{{"); !errors.As(err, &syntax) {
		t.Errorf("err = %v, want a *CompilerSyntaxError", err)
	} else if !strings.Contains(err.Error(), "bad.js") || errors.Unwrap(err) == nil {
		t.Errorf("the error does not say where: %v", err)
	}
	if _, err := r.RunString("still not {{{"); !errors.As(err, &syntax) {
		t.Errorf("RunString: err = %v, want a *CompilerSyntaxError", err)
	}
	var ex *Exception
	if _, err := r.RunScript("throws.js", "null.x"); !errors.As(err, &ex) || !strings.Contains(err.Error(), "throws.js") {
		t.Errorf("RunScript: err = %v, want an *Exception that names the script", err)
	}
	// Syntax the binding used to lower before it could run.
	for _, src := range []string{
		"(async function* () { for await (const x of []) {} })",
		"class A { #p = 1; static #q; static { A.done = true; } }",
		"1_000n ** 2n",
		"({a: 1})?.a ?? 2",
		"/(?<year>\\d{4})/v",
		"(function () { return import('./x.js'); })",
	} {
		if _, err := Compile("modern.js", src); err != nil {
			t.Errorf("%s: %v", src, err)
		}
	}
}

func TestTimeSource(t *testing.T) {
	r := New()
	at := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	r.SetTimeSource(func() time.Time { return at })
	if got := run(t, r, "new Date().toISOString()").String(); got != "2001-02-03T04:05:06.000Z" {
		t.Errorf("the date is %s", got)
	}
	at = at.Add(time.Hour)
	if got := run(t, r, "Date.now()").ToInteger(); got != at.UnixMilli() {
		t.Errorf("Date.now() = %d, want %d", got, at.UnixMilli())
	}
}

// An interrupt that finds nothing running ends the next script before it
// starts, once, and the runtime goes on.
func TestInterruptWhileIdle(t *testing.T) {
	r := New()
	fn, _ := AssertFunction(run(t, r, "(function () { return 1; })"))
	o := r.NewObject()

	r.Interrupt("budget")
	// What is not a script is not what the interrupt waits for.
	if err := o.Set("a", 1); err != nil {
		t.Errorf("Set with an interrupt pending: %v", err)
	}
	if v := o.Get("a"); v == nil || v.ToInteger() != 1 {
		t.Errorf("Get with an interrupt pending: %v", v)
	}
	var interrupted *InterruptedError
	if _, err := fn(nil); !errors.As(err, &interrupted) || interrupted.Value() != "budget" || interrupted.Error() != "budget" {
		t.Errorf("the call after an interrupt: err = %v", err)
	}
	if r.Stopped() {
		t.Fatal("an interrupt that stopped nothing stopped the runtime")
	}
	if v, err := fn(nil); err != nil || v.ToInteger() != 1 {
		t.Errorf("the call after that: %v, %v", v, err)
	}

	r.Interrupt("again")
	if _, err := r.RunString("1"); !errors.As(err, &interrupted) || interrupted.Value() != "again" {
		t.Errorf("the script after an interrupt: err = %v", err)
	}
	r.Interrupt("cleared")
	r.ClearInterrupt()
	if v, err := r.RunString("2"); err != nil || v.ToInteger() != 2 {
		t.Errorf("the script after ClearInterrupt: %v, %v", v, err)
	}

	cause := errors.New("cancelled")
	r.Interrupt(cause)
	if _, err := r.RunString("3"); !errors.Is(err, cause) {
		t.Errorf("err = %v, want one that is the interrupt's error", err)
	}
}

// An interrupt that finds a script running stops it, and the runtime with
// it. Nothing a stopped runtime is asked for panics.
func TestInterruptWhileRunning(t *testing.T) {
	tests := map[string]func(r *Runtime) error{
		"script": func(r *Runtime) error {
			_, err := r.RunString("for (;;) {}")
			return err
		},
		"function": func(r *Runtime) error {
			f, _ := AssertFunction(run(t, r, "(function () { for (;;) {} })"))
			_, err := f(nil)
			return err
		},
		"catching": func(r *Runtime) error {
			_, err := r.RunString("for (;;) { try { for (;;) {} } catch (e) {} finally { continue; } }")
			return err
		},
		"host function": func(r *Runtime) error {
			r.Set("spin", func(c FunctionCall) Value {
				f, _ := AssertFunction(c.Argument(0))
				if _, err := f(nil); err != nil {
					panic(err)
				}
				return nil
			})
			_, err := r.RunString("try { spin(function () { for (;;) {} }); } catch (e) {} globalThis.after = true;")
			return err
		},
		"getter": func(r *Runtime) (err error) {
			o := run(t, r, "({get loop() { for (;;) {} }})").(*Object)
			if v := o.Get("loop"); v != nil {
				return errors.New("the getter returned")
			}
			return r.interrupted()
		},
		"module": func(r *Runtime) error { return r.RunModule("https://example.test/m.js", "for (;;) {}") },
		"promise job": func(r *Runtime) error {
			_, err := r.RunString("Promise.resolve().then(function () { for (;;) {} })")
			return err
		},
	}
	for name, spin := range tests {
		t.Run(name, func(t *testing.T) {
			r := New()
			kept := r.NewObject()
			keptFn, _ := AssertFunction(run(t, r, "(function () { return 1; })"))
			promise, resolve, _ := r.NewPromise()
			buf := r.NewArrayBuffer([]byte{1, 2})
			timer := time.AfterFunc(20*time.Millisecond, func() { r.Interrupt("budget") })
			defer timer.Stop()

			done := make(chan error, 1)
			go func() { done <- spin(r) }()
			var err error
			select {
			case err = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("the script was not stopped")
			}
			var interrupted *InterruptedError
			if !errors.As(err, &interrupted) || interrupted.Value() != "budget" {
				t.Errorf("err = %v, want the interrupt", err)
			}
			if !r.Stopped() {
				t.Fatal("the runtime is not stopped")
			}
			if v := r.Get("after"); v != nil {
				t.Error("the script went on after the interrupt")
			}

			// Calls into JavaScript fail with the interrupt.
			if _, err := r.RunString("1"); !errors.As(err, &interrupted) {
				t.Errorf("RunString: err = %v", err)
			}
			if _, err := keptFn(nil); !errors.As(err, &interrupted) {
				t.Errorf("a function: err = %v", err)
			}
			if err := r.ImportModule("https://example.test/m.js"); !errors.As(err, &interrupted) {
				t.Errorf("ImportModule: err = %v", err)
			}
			if err := resolve(1); !errors.As(err, &interrupted) {
				t.Errorf("resolve: err = %v", err)
			}
			if err := kept.Set("a", 1); !errors.As(err, &interrupted) {
				t.Errorf("Set: err = %v", err)
			}
			// Everything else does nothing.
			if v := kept.Get("a"); v != nil {
				t.Errorf("Get = %v", v)
			}
			if kept.Keys() != nil || kept.ClassName() != "Object" || kept.String() != "" || kept.Export() != nil {
				t.Error("an object of a stopped runtime has something to say")
			}
			if promise.State() != PromiseStatePending || !IsUndefined(promise.Result()) {
				t.Error("a promise of a stopped runtime is not pending")
			}
			if got := buf.Bytes(); len(got) != 2 {
				t.Errorf("the bytes Go made are gone: %v", got)
			}
			made := []*Object{
				r.NewObject(), r.NewArray(1), r.CreateObject(nil), r.NewTypeError("x"), r.NewGoError(errors.New("x")),
				r.NewDynamicObject(mapObject{}), r.ToValue(func(FunctionCall) Value { return nil }).(*Object),
				r.ToValue(func(ConstructorCall) *Object { return nil }).(*Object), valueString("s").ToObject(r),
				r.NewArrayBuffer(nil).o, r.ToValue(map[string]int{"a": 1}).(*Object),
			}
			for i, o := range made {
				if o == nil {
					t.Fatalf("object %d of a stopped runtime is nil", i)
				}
				_ = o.Set("x", 1)
				_ = o.Delete("x")
				_ = o.SetPrototype(kept)
				_ = o.DefineDataProperty("x", valueNumber(1), FlagTrue, FlagTrue, FlagTrue)
				_ = o.DefineAccessorProperty("y", nil, nil, FlagTrue, FlagTrue)
				_ = o.DefineDataPropertySymbol(SymToStringTag, valueString("x"), FlagTrue, FlagTrue, FlagTrue)
				_ = o.SetSymbol(NewSymbol("s"), 1)
				_, _, _, _, _ = o.GetSymbol(SymIterator), o.ToFloat(), o.ToInteger(), o.Export(), o.ClassName()
			}
			if _, err := r.New(made[6]); err == nil {
				t.Error("New did not fail")
			}
			r.ForOf(made[1], func(Value) bool { t.Error("ForOf iterated"); return false })
			r.SetTimeSource(time.Now)
			r.OnUnhandledRejection(func(*Promise) {})
			r.SetModuleHost(ModuleHost{})
			if p, _, reject := r.NewPromise(); p == nil || reject("x") == nil {
				t.Error("NewPromise of a stopped runtime")
			}
			_ = ArrayBuffer{kept}.Bytes()
			_ = buf.Detach()
			r.Interrupt("once more")
			r.ClearInterrupt()
		})
	}
}

// Runtimes are independent: each can run on a goroutine of its own, and
// they can share a program.
func TestRuntimesAreIndependent(t *testing.T) {
	p, err := Compile("sum.js", "var s = 0; for (var i = 0; i < 20000; i++) s += i; s")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := New()
			r.Set("host", func(c FunctionCall) Value { return valueNumber(c.Argument(0).ToFloat() * 2) })
			for j := 0; j < 5; j++ {
				v, err := r.RunProgram(p)
				if err != nil || v.ToInteger() != 199990000 {
					t.Errorf("the sum is %v, %v", v, err)
				}
				if v, err := r.RunString("host(21)"); err != nil || v.ToInteger() != 42 {
					t.Errorf("host(21) = %v, %v", v, err)
				}
			}
		}()
	}
	wg.Wait()
}

// Interrupt comes from another goroutine while the runtime's own makes
// calls of every length: neither waits for the other, and each call ends
// one way or the other.
func TestInterruptRacesWithCalls(t *testing.T) {
	for i := 0; i < 20; i++ {
		r := New()
		o := r.NewObject()
		stop := make(chan struct{})
		go func() {
			time.Sleep(time.Duration(i) * 50 * time.Microsecond)
			r.Interrupt("race")
			close(stop)
		}()
		for done := false; !done; {
			select {
			case <-stop:
				done = true
			default:
			}
			_ = o.Set("a", 1)
			_ = o.Get("a")
			if _, err := r.RunString("var n = 0; for (var i = 0; i < 100; i++) n++; n"); err != nil {
				var interrupted *InterruptedError
				if !errors.As(err, &interrupted) {
					t.Fatalf("err = %v", err)
				}
			}
			r.ClearInterrupt()
		}
	}
}

// A page's script is not to be trusted: one that would run, recurse or
// nest for ever ends in an error or is stopped, and none of them takes the
// process with it.
func TestHostileScriptsEnd(t *testing.T) {
	// Whether text nested this deep parses is the parser's to say, as long
	// as it says it.
	_, _ = Compile("deep.js", strings.Repeat("(", 200000)+"1"+strings.Repeat(")", 200000))
	if _, err := Compile("deep.js", strings.Repeat("[", 200000)); err == nil {
		t.Error("200000 unclosed brackets parse")
	}
	tests := map[string]string{
		"recursion":             `(function f() { return f() + 1; })()`,
		"mutual recursion":      `var a = function () { return b(); }, b = function () { return a(); }; a()`,
		"recursion in a getter": `var o = {get x() { return this.x; }}; o.x`,
		"recursive toString":    `var o = {toString: function () { return String(o); }}; String(o)`,
		"proxy of proxy":        `var p = {}; for (var i = 0; i < 1e6; i++) p = new Proxy(p, {}); p.x`,
		"regexp backtracking":   `/^(a+)+$/.test("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa!")`,
		"string doubling":       `var s = "x"; for (;;) s += s;`,
		"array growth":          `var a = []; for (;;) a.push(a);`,
		"deep JSON":             `JSON.parse("[".repeat(1e6) + "]".repeat(1e6))`,
		"deep array join":       `var a = []; for (var i = 0; i < 1e6; i++) a = [a]; String(a)`,
		"sort that never ends":  `[3, 2, 1].sort(function () { for (;;) {} })`,
		"replace callback":      `"aaaa".replace(/a/g, function () { for (;;) {} })`,
		"await in a loop":       `(async function () { for (;;) await 0; })()`,
		"generator":             `Array.from((function* () { for (;;) yield 1; })())`,
	}
	for name, src := range tests {
		t.Run(name, func(t *testing.T) {
			r := New()
			timer := time.AfterFunc(300*time.Millisecond, func() { r.Interrupt("budget") })
			defer timer.Stop()
			done := make(chan error, 1)
			go func() {
				_, err := r.RunString(src)
				done <- err
			}()
			select {
			case err := <-done:
				var ex *Exception
				var interrupted *InterruptedError
				switch {
				case errors.As(err, &ex), errors.As(err, &interrupted):
				case err == nil:
					// It ended by itself: that is an end too.
				default:
					t.Errorf("err = %v (%T)", err, err)
				}
			case <-time.After(20 * time.Second):
				t.Fatal("the script did not end")
			}
		})
	}
}
