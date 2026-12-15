// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package jsvm

import (
	"bytes"
	"reflect"
	"testing"
)

func TestPromise(t *testing.T) {
	r := New()
	p, resolve, _ := r.NewPromise()
	r.Set("p", p)
	run(t, r, `var seen = []; p.then(function (v) { seen.push("then " + v); });`)
	if p.State() != PromiseStatePending || !IsUndefined(p.Result()) {
		t.Errorf("a new promise is %v with %v", p.State(), p.Result())
	}
	if err := resolve("done"); err != nil {
		t.Fatal(err)
	}
	if p.State() != PromiseStateFulfilled || p.Result().String() != "done" {
		t.Errorf("a resolved promise is %v with %v", p.State(), p.Result())
	}
	// Its reactions ran before resolve returned.
	if got := run(t, r, "seen.join()").String(); got != "then done" {
		t.Errorf("the reactions that ran: %q", got)
	}
	// Settling it again does nothing.
	if err := resolve("again"); err != nil || p.Result().String() != "done" {
		t.Errorf("resolving again: %v, %v", p.Result(), err)
	}

	q, _, reject := r.NewPromise()
	r.Set("q", q)
	run(t, r, `q.catch(function (e) { seen.push("caught " + e.message); });`)
	if err := reject(r.NewTypeError("no")); err != nil {
		t.Fatal(err)
	}
	if q.State() != PromiseStateRejected || q.Result().(*Object).Get("message").String() != "no" {
		t.Errorf("a rejected promise is %v with %v", q.State(), q.Result())
	}
	if got := run(t, r, "seen.join()").String(); got != "then done,caught no" {
		t.Errorf("the reactions that ran: %q", got)
	}

	// A promise of JavaScript's is a *Promise too, and the same one each
	// time.
	js := run(t, r, "var made = Promise.resolve(7); made").Export().(*Promise)
	if js.State() != PromiseStateFulfilled || js.Result().ToInteger() != 7 {
		t.Errorf("a promise of JavaScript's is %v with %v", js.State(), js.Result())
	}
	if run(t, r, "made").Export().(*Promise) != js || r.ToValue(js) != r.Get("made") {
		t.Error("one promise is two")
	}
	// Resolved from inside a host function, its reactions wait for the
	// script, as a promise job does.
	late, resolveLate, _ := r.NewPromise()
	r.Set("late", late)
	r.Set("resolveLate", func(FunctionCall) Value { _ = resolveLate(1); return nil })
	if got := run(t, r, `var order = []; late.then(function () { order.push("reaction"); }); resolveLate(); order.push("script"); order.join()`).String(); got != "script" {
		t.Errorf("a reaction ran inside the script: %s", got)
	}
	if got := run(t, r, "order.join()").String(); got != "script,reaction" {
		t.Errorf("the order is %s", got)
	}
}

func TestUnhandledRejections(t *testing.T) {
	r := New()
	var reported []string
	r.OnUnhandledRejection(func(p *Promise) {
		if p.State() != PromiseStateRejected {
			t.Errorf("a reported promise is %v", p.State())
		}
		reported = append(reported, p.Result().String())
	})
	run(t, r, `
		Promise.reject("unhandled");
		Promise.reject("handled").catch(function () {});
		var later = Promise.reject("handled later");
		Promise.resolve().then(function () { later.catch(function () {}); });
		(async function () { throw "from async"; })();
		new Promise(function (_, reject) { reject("from executor"); }).then(function () {});
	`)
	if want := []string{"unhandled", "from async", "from executor"}; !reflect.DeepEqual(reported, want) {
		t.Errorf("reported %q, want %q", reported, want)
	}
	// A handler that comes after the report does not take it back, and
	// brings no second one.
	reported = nil
	run(t, r, "var slow = Promise.reject('slow');")
	run(t, r, "slow.catch(function () {});")
	if want := []string{"slow"}; !reflect.DeepEqual(reported, want) {
		t.Errorf("reported %q, want %q", reported, want)
	}
	// The function may run JavaScript, and may panic.
	reported = nil
	r.OnUnhandledRejection(func(p *Promise) {
		reported = append(reported, run(t, r, "'ran script'").String())
		panic("a panic of the host's")
	})
	run(t, r, "Promise.reject(1); Promise.reject(2);")
	if len(reported) != 2 || r.Stopped() {
		t.Errorf("reported %q, stopped %v", reported, r.Stopped())
	}
	reported = nil
	r.OnUnhandledRejection(nil)
	run(t, r, "Promise.reject(3);")
	if reported != nil {
		t.Errorf("reported %q with no function set", reported)
	}
}

func TestArrayBufferOfGo(t *testing.T) {
	r := New()
	data := []byte{1, 2, 3, 4}
	buf := r.NewArrayBuffer(data)
	r.Set("buf", buf)
	// One memory: each side sees the other's writes.
	run(t, r, "var view = new Uint8Array(buf); view[0] = 9;")
	if data[0] != 9 || &buf.Bytes()[0] != &data[0] {
		t.Errorf("JavaScript's write did not reach Go's bytes: %v", data)
	}
	data[1] = 8
	if got := run(t, r, "view.join()").String(); got != "9,8,3,4" {
		t.Errorf("Go's write did not reach JavaScript: %s", got)
	}
	if exported, ok := r.Get("buf").Export().(ArrayBuffer); !ok || &exported.Bytes()[0] != &data[0] {
		t.Error("the buffer does not export as itself")
	}
	if !buf.Detach() {
		t.Fatal("Detach did nothing")
	}
	if got := run(t, r, "[buf.byteLength, view.length].join()").String(); got != "0,0" {
		t.Errorf("after Detach the lengths are %s", got)
	}
	if buf.Bytes() != nil {
		t.Error("a detached buffer has bytes")
	}
	if (ArrayBuffer{}).Bytes() != nil || (ArrayBuffer{}).Detach() {
		t.Error("the zero ArrayBuffer has bytes, or detaches")
	}
}

func TestArrayBufferOfJavaScript(t *testing.T) {
	r := New()
	js := run(t, r, "var made = new Uint8Array([1, 2, 3, 4]); made.buffer").Export().(ArrayBuffer)
	if got := js.Bytes(); !bytes.Equal(got, []byte{1, 2, 3, 4}) {
		t.Fatalf("Bytes() = %v", got)
	}
	// Outside a host function the bytes are a copy.
	js.Bytes()[0] = 100
	if got := run(t, r, "made[0]").ToInteger(); got != 1 {
		t.Errorf("a write to the copy reached the buffer: %d", got)
	}
	// What a host function writes is in the buffer when it returns.
	r.Set("fill", func(c FunctionCall) Value {
		b := c.Argument(0).Export().(ArrayBuffer).Bytes()
		for i := range b {
			b[i] = byte(0xA0 + i)
		}
		return nil
	})
	r.Set("read", func(c FunctionCall) Value {
		return valueNumber(c.Argument(0).Export().(ArrayBuffer).Bytes()[1])
	})
	if got := run(t, r, "fill(made.buffer); made.join()").String(); got != "160,161,162,163" {
		t.Errorf("after fill the buffer is %s", got)
	}
	if got := run(t, r, "made[1] = 5; read(made.buffer) + ',' + made.join()").String(); got != "5,160,5,162,163" {
		t.Errorf("after read the buffer is %s", got)
	}
	// Nested host functions each write back their own.
	r.Set("outer", func(c FunctionCall) Value {
		b := c.Argument(0).Export().(ArrayBuffer).Bytes()
		inner, _ := AssertFunction(c.Argument(1))
		if _, err := inner(nil); err != nil {
			panic(err)
		}
		b[3] = 33
		return nil
	})
	if got := run(t, r, "var other = new Uint8Array(2); outer(made.buffer, function () { fill(other.buffer); }); made.join() + '|' + other.join()").String(); got != "160,5,162,33|160,161" {
		t.Errorf("after nested writes the buffers are %s", got)
	}
	// A detached buffer has no bytes.
	if got := run(t, r, "var gone = new ArrayBuffer(8); gone.transfer(); gone").Export().(ArrayBuffer).Bytes(); len(got) != 0 {
		t.Errorf("a detached buffer has bytes: %v", got)
	}
}
