// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package jsvm

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestHostFunction(t *testing.T) {
	r := New()
	var got FunctionCall
	r.Set("f", func(c FunctionCall) Value {
		got = c
		return c.Argument(0)
	})
	if v := run(t, r, `f.call("receiver", 1, "two", null)`); v.ToInteger() != 1 {
		t.Errorf("the function returned %v", v)
	}
	if len(got.Arguments) != 3 || got.Argument(1).String() != "two" || !IsNull(got.Argument(2)) || !IsUndefined(got.Argument(3)) {
		t.Errorf("the arguments are %v", got.Arguments)
	}
	if got.This.String() != "receiver" {
		t.Errorf("this = %v", got.This)
	}
	// A nil result is undefined.
	r.Set("nothing", func(FunctionCall) Value { return nil })
	if v := run(t, r, "nothing()"); !IsUndefined(v) {
		t.Errorf("a nil result is %v", v)
	}
	// The object passed in is the object Go already has.
	o := r.NewObject()
	r.Set("o", o)
	r.Set("same", func(c FunctionCall) Value { return valueBool(c.Argument(0) == Value(o)) })
	if !run(t, r, "same(o)").ToBoolean() {
		t.Error("an argument is not the object Go has")
	}
	if fn := r.Get("f").Export().(func(FunctionCall) Value); fn == nil {
		t.Error("a host function does not export as itself")
	}
}

func TestHostFunctionPanicIsThrown(t *testing.T) {
	r := New()
	sentinel := errors.New("a Go error")
	r.Set("throwValue", func(FunctionCall) Value { panic(r.NewTypeError("bad %s", "thing")) })
	r.Set("throwString", func(FunctionCall) Value { panic(r.ToValue("just a string")) })
	r.Set("throwGoError", func(FunctionCall) Value { panic(r.NewGoError(sentinel)) })
	r.Set("throwError", func(FunctionCall) Value { panic(sentinel) })
	r.Set("throwOther", func(c FunctionCall) Value { return c.Arguments[len(c.Arguments)+3] })
	r.Set("rethrow", func(c FunctionCall) Value {
		f, _ := AssertFunction(c.Argument(0))
		if _, err := f(Undefined()); err != nil {
			panic(err)
		}
		return nil
	})
	tests := map[string]string{
		`try { throwValue(); } catch (e) { e instanceof TypeError && e.message }`:                                             "bad thing",
		`try { throwString(); } catch (e) { e }`:                                                                              "just a string",
		`try { throwGoError(); } catch (e) { e instanceof Error && e.message }`:                                               "a Go error",
		`try { throwError(); } catch (e) { e instanceof Error && e.message }`:                                                 "a Go error",
		`try { throwOther(); } catch (e) { e instanceof Error && /index out of range/.test(e.message) }`:                      "true",
		`try { rethrow(function () { throw new RangeError("inner"); }); } catch (e) { e instanceof RangeError && e.message }`: "inner",
	}
	for src, want := range tests {
		if got := run(t, r, src).String(); got != want {
			t.Errorf("%s = %q, want %q", src, got, want)
		}
	}
	// The runtime goes on after each of them, and an exception that
	// reaches Go unwraps to the Go error it was made of.
	_, err := r.RunString("throwGoError()")
	var ex *Exception
	if !errors.As(err, &ex) || !errors.Is(err, sentinel) {
		t.Errorf("err = %v, want an *Exception that is the Go error", err)
	}
	if !strings.Contains(ex.Error(), "a Go error") || ex.String() != ex.Error() {
		t.Errorf("the exception describes itself as %q", ex.Error())
	}
}

func TestToValueOfGoFunctions(t *testing.T) {
	r := New()
	r.Set("add", func(a, b int) int { return a + b })
	r.Set("greet", func(name string, loud bool) string {
		if loud {
			return strings.ToUpper(name) + "!"
		}
		return name
	})
	r.Set("half", func(f float64) float64 { return f / 2 })
	r.Set("sum", func(nums ...float64) float64 {
		t := 0.0
		for _, n := range nums {
			t += n
		}
		return t
	})
	r.Set("fail", func(msg string) (string, error) {
		if msg != "" {
			return "", errors.New(msg)
		}
		return "fine", nil
	})
	r.Set("raw", func(v Value, c FunctionCall) bool { return v == c.Argument(0) && len(c.Arguments) == 2 })
	r.Set("noResult", func() {})
	r.Set("takesObject", func(o *Object) bool { return o != nil })
	tests := map[string]string{
		`add(1, "2")`:        "3",
		`add()`:              "0",
		`greet("a", 1)`:      "A!",
		`greet("a")`:         "a",
		`half(3)`:            "1.5",
		`sum(1, 2, 3.5)`:     "6.5",
		`sum()`:              "0",
		`fail("")`:           "fine",
		`raw(1, 2)`:          "true",
		`noResult()`:         "undefined",
		`takesObject({})`:    "true",
		`takesObject("str")`: "false",
		`try { fail("went wrong"); } catch (e) { e.message }`: "went wrong",
	}
	for src, want := range tests {
		if got := run(t, r, src).String(); got != want {
			t.Errorf("%s = %q, want %q", src, got, want)
		}
	}
}

func TestToValue(t *testing.T) {
	r := New()
	type name string
	var nilObject *Object
	var nilPromise *Promise
	var nilPointer *int
	r.Set("vals", []interface{}{
		nil, "s", true, 1, int64(2), 2.5, int8(-3), uint16(4), float32(0.5), name("named"),
		[]string{"a", "b"}, [2]int{7, 8}, map[string]interface{}{"b": 2, "a": []int{1}}, map[string]string{"k": "v"},
		nilObject, nilPromise, nilPointer, Undefined(), ArrayBuffer{},
	})
	want := `[null,"s",true,1,2,2.5,-3,4,0.5,"named",["a","b"],[7,8],{"a":[1],"b":2},{"k":"v"},null,null,null,null,null]`
	if got := run(t, r, "JSON.stringify(vals)").String(); got != want {
		t.Errorf("the values are\n%s, want\n%s", got, want)
	}
	if !run(t, r, "vals[17] === undefined && Object.keys(vals[12]).join() === 'a,b'").ToBoolean() {
		t.Error("undefined is not undefined, or a map's keys are not in order")
	}
}

func TestHostConstructor(t *testing.T) {
	r := New()
	var calls []ConstructorCall
	ctor := r.ToValue(func(c ConstructorCall) *Object {
		calls = append(calls, c)
		c.This.Set("first", c.Argument(0))
		return nil
	}).(*Object)
	proto := r.NewObject()
	proto.Set("describe", func(c FunctionCall) Value { return valueString("thing " + c.This.(*Object).Get("first").String()) })
	ctor.Set("prototype", proto)
	r.Set("Thing", ctor)

	if got := run(t, r, `var a = new Thing("a", 2); [a instanceof Thing, a.describe(), a.first].join()`).String(); got != "true,thing a,a" {
		t.Errorf("new Thing gave %s", got)
	}
	if c := calls[0]; c.NewTarget != ctor || len(c.Arguments) != 2 || !IsUndefined(c.Argument(5)) {
		t.Errorf("the constructor was called with %+v", c)
	}
	// Called without new, it still makes one.
	if got := run(t, r, `var b = Thing("b"); [b instanceof Thing, b.describe()].join()`).String(); got != "true,thing b" {
		t.Errorf("Thing() gave %s", got)
	}
	if calls[1].NewTarget != ctor {
		t.Error("without new, the new target is not the constructor")
	}
	// A class can extend it: the object is the subclass's.
	got := run(t, r, `class Sub extends Thing { constructor() { super("sub"); this.own = 1; } describe() { return "sub of " + super.describe(); } }
		var s = new Sub(); [s instanceof Sub, s instanceof Thing, s.describe(), Object.getPrototypeOf(s) === Sub.prototype].join()`).String()
	if got != "true,true,sub of thing sub,true" {
		t.Errorf("a subclass gave %s", got)
	}
	if calls[2].NewTarget != run(t, r, "Sub") {
		t.Error("the new target is not the subclass")
	}

	// What the constructor returns replaces the new object.
	other := r.NewObject()
	other.Set("other", true)
	r.Set("Replaced", func(ConstructorCall) *Object { return other })
	if !run(t, r, "new Replaced().other === true").ToBoolean() {
		t.Error("the returned object did not replace the new one")
	}
	// A panic is thrown, as in a host function.
	r.Set("Throws", func(ConstructorCall) *Object { panic(r.NewTypeError("Illegal constructor")) })
	if got := run(t, r, "try { new Throws(); } catch (e) { e.message }").String(); got != "Illegal constructor" {
		t.Errorf("a constructor that panics gave %s", got)
	}
}

func TestCallingJavaScript(t *testing.T) {
	r := New()
	fn, ok := AssertFunction(run(t, r, `(function (a, b) { "use strict"; return [typeof this, String(this), a, b].join(); })`))
	if !ok {
		t.Fatal("a function is not a function")
	}
	tests := []struct {
		this Value
		want string
	}{
		{nil, "undefined,undefined,1,x"},
		{Undefined(), "undefined,undefined,1,x"},
		{Null(), "object,null,1,x"},
		{valueString("s"), "string,s,1,x"},
		{valueNumber(4), "number,4,1,x"},
		{r.NewArray(1, 2), "object,1,2,1,x"},
	}
	for _, tt := range tests {
		v, err := fn(tt.this, valueNumber(1), valueString("x"))
		if err != nil || v.String() != tt.want {
			t.Errorf("fn(%v) = %v, %v; want %s", tt.this, v, err, tt.want)
		}
	}
	for _, v := range []Value{nil, Undefined(), valueString("f"), r.NewObject(), (*Object)(nil)} {
		if _, ok := AssertFunction(v); ok {
			t.Errorf("%v is a function", v)
		}
		if _, ok := AssertConstructor(v); ok {
			t.Errorf("%v is a constructor", v)
		}
	}

	thrower, _ := AssertFunction(run(t, r, `(function () { throw new RangeError("out of range"); })`))
	_, err := thrower(nil)
	var ex *Exception
	if !errors.As(err, &ex) {
		t.Fatalf("err = %v, want an *Exception", err)
	}
	if thrown := ex.Value().(*Object); thrown.ClassName() != "Error" || thrown.Get("message").String() != "out of range" {
		t.Errorf("the exception's value is %v", thrown)
	}
	if !strings.Contains(ex.Error(), "RangeError: out of range") {
		t.Errorf("the exception describes itself as %q", ex.Error())
	}

	// Promise jobs run before the call returns.
	async, _ := AssertFunction(run(t, r, `(function () { Promise.resolve().then(function () { globalThis.ranJob = true; }); })`))
	if _, err := async(nil); err != nil {
		t.Fatal(err)
	}
	if v := r.Get("ranJob"); v == nil || !v.ToBoolean() {
		t.Error("the promise job did not run before the call returned")
	}
}

func TestConstructing(t *testing.T) {
	r := New()
	run(t, r, `class Base { constructor(a) { this.a = a; this.target = new.target.name; } }
		class Derived extends Base {}`)
	o, err := r.New(run(t, r, "Base"), valueNumber(1))
	if err != nil || o.Get("a").ToInteger() != 1 || o.Get("target").String() != "Base" {
		t.Errorf("New(Base) = %v, %v", o, err)
	}
	construct, ok := AssertConstructor(run(t, r, "Base"))
	if !ok {
		t.Fatal("a class is not a constructor")
	}
	o, err = construct(run(t, r, "Derived").(*Object), valueNumber(2))
	if err != nil || o.Get("target").String() != "Derived" {
		t.Errorf("constructing with a new target: %v, %v", o, err)
	}
	r.Set("derived", o)
	if !run(t, r, "derived instanceof Derived").ToBoolean() {
		t.Error("the object is not of the new target's class")
	}
	if _, err := r.New(valueNumber(1)); err == nil {
		t.Error("New of a number did not fail")
	}
	var ex *Exception
	if _, err := r.New(run(t, r, "(function () { throw new Error('no'); })")); !errors.As(err, &ex) {
		t.Errorf("a constructor that throws: err = %v", err)
	}
}

func TestForOf(t *testing.T) {
	r := New()
	collect := func(src string, limit int) []string {
		var out []string
		r.ForOf(run(t, r, src), func(v Value) bool {
			out = append(out, v.String())
			return len(out) < limit
		})
		return out
	}
	if got, want := collect(`["a", "b", "c"]`, 10), []string{"a", "b", "c"}; !reflect.DeepEqual(got, want) {
		t.Errorf("an array gave %v", got)
	}
	if got, want := collect(`new Set([1, 2, 3])`, 2), []string{"1", "2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("a set, stopped after two, gave %v", got)
	}
	if got, want := collect(`(function* () { yield "x"; yield "y"; })()`, 10), []string{"x", "y"}; !reflect.DeepEqual(got, want) {
		t.Errorf("a generator gave %v", got)
	}
	defer func() {
		if _, ok := recover().(*Exception); !ok {
			t.Error("iterating over what is not iterable did not panic with an *Exception")
		}
	}()
	r.ForOf(valueNumber(1), func(Value) bool { return true })
}
