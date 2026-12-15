// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package jsvm

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestOneObjectForEachObject(t *testing.T) {
	r := New()
	run(t, r, "var o = {inner: {}}; var same = o;")
	o := r.Get("o").(*Object)
	if r.Get("same") != Value(o) {
		t.Error("one object came to Go as two")
	}
	if o.Get("inner") != o.Get("inner") {
		t.Error("a property's object came to Go as two")
	}
	if !o.SameAs(r.Get("same")) || o.SameAs(o.Get("inner")) || o.SameAs(Undefined()) {
		t.Error("SameAs does not tell the object from another")
	}
	byObject := map[*Object]string{o: "o"}
	if byObject[r.Get("same").(*Object)] != "o" {
		t.Error("an object does not key a map")
	}
	if r.GlobalObject() != run(t, r, "globalThis") {
		t.Error("GlobalObject is not globalThis")
	}
	if o.ToObject(r) != o || !o.ToBoolean() {
		t.Error("an object is not itself, or not truthy")
	}
}

func TestGetTellsAbsentFromUndefined(t *testing.T) {
	r := New()
	o := run(t, r, "({a: 1, u: undefined, n: null, get g() { return 'got'; }, __proto__: {inherited: true}})").(*Object)
	if v := o.Get("absent"); v != nil {
		t.Errorf("Get(absent) = %v, want nil", v)
	}
	if v := o.Get("u"); v == nil || !IsUndefined(v) {
		t.Errorf("Get(u) = %v, want undefined", v)
	}
	if v := o.Get("n"); !IsNull(v) {
		t.Errorf("Get(n) = %v, want null", v)
	}
	if v := o.Get("a"); v.ToInteger() != 1 {
		t.Errorf("Get(a) = %v, want 1", v)
	}
	if v := o.Get("g"); v.String() != "got" {
		t.Errorf("Get(g) = %v, want got", v)
	}
	if v := o.Get("inherited"); v == nil || !v.ToBoolean() {
		t.Errorf("Get(inherited) = %v, want true", v)
	}
	if v := r.Get("noSuchGlobal"); v != nil {
		t.Errorf("Runtime.Get(noSuchGlobal) = %v, want nil", v)
	}
}

func TestSetDeleteKeys(t *testing.T) {
	r := New()
	o := r.NewObject()
	for _, k := range []string{"b", "a", "2", "1"} {
		if err := o.Set(k, k+"!"); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := o.Keys(), []string{"1", "2", "b", "a"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Keys() = %v, want %v", got, want)
	}
	if err := o.Delete("b"); err != nil {
		t.Fatal(err)
	}
	if o.Get("b") != nil {
		t.Error("a deleted property is still there")
	}
	if err := r.Set("o", o); err != nil {
		t.Fatal(err)
	}
	if got := run(t, r, "JSON.stringify(o)").String(); got != `{"1":"1!","2":"2!","a":"a!"}` {
		t.Errorf("the object is %s", got)
	}

	// A property that cannot be written, or deleted, is an exception, as in
	// strict mode.
	frozen := run(t, r, "Object.freeze({a: 1})").(*Object)
	var ex *Exception
	if err := frozen.Set("a", 2); !errors.As(err, &ex) {
		t.Errorf("Set on a frozen object: err = %v, want an *Exception", err)
	}
	if err := frozen.Delete("a"); !errors.As(err, &ex) {
		t.Errorf("Delete on a frozen object: err = %v, want an *Exception", err)
	}
	thrower := run(t, r, "({set a(v) { throw new RangeError('no ' + v); }})").(*Object)
	if err := thrower.Set("a", 3); !errors.As(err, &ex) || ex.Value().(*Object).Get("message").String() != "no 3" {
		t.Errorf("Set with a setter that throws: err = %v", err)
	}
}

func TestGetPanicsWithWhatAGetterThrows(t *testing.T) {
	r := New()
	o := run(t, r, "({get a() { throw new RangeError('boom'); }})").(*Object)
	defer func() {
		ex, ok := recover().(*Exception)
		if !ok || ex.Value().(*Object).Get("name").String() != "RangeError" {
			t.Errorf("Get panicked with %v, want the RangeError", ex)
		}
		// The runtime goes on.
		if got := run(t, r, "1 + 1").ToInteger(); got != 2 {
			t.Errorf("after the panic 1 + 1 = %d", got)
		}
	}()
	o.Get("a")
	t.Error("Get returned")
}

func TestDefineProperties(t *testing.T) {
	r := New()
	o := r.NewObject()
	r.Set("o", o)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(o.DefineDataProperty("fixed", valueNumber(1), FlagFalse, FlagFalse, FlagTrue))
	must(o.DefineDataProperty("hidden", valueNumber(2), FlagTrue, FlagTrue, FlagFalse))
	must(o.DefineDataProperty("unset", valueNumber(3), FlagNotSet, FlagNotSet, FlagNotSet))
	stored := 10.0
	getter := r.ToValue(func(FunctionCall) Value { return valueNumber(stored) })
	setter := r.ToValue(func(c FunctionCall) Value { stored = c.Argument(0).ToFloat(); return Undefined() })
	must(o.DefineAccessorProperty("acc", getter, setter, FlagTrue, FlagTrue))
	must(o.DefineAccessorProperty("readonly", getter, nil, FlagFalse, FlagFalse))

	desc := func(name string) string {
		return run(t, r, `(function () { var d = Object.getOwnPropertyDescriptor(o, "`+name+`");
			return [d.writable, d.configurable, d.enumerable, typeof d.get, typeof d.set].join(); })()`).String()
	}
	for name, want := range map[string]string{
		"fixed":    "false,false,true,undefined,undefined",
		"hidden":   "true,true,false,undefined,undefined",
		"unset":    "false,false,false,undefined,undefined",
		"acc":      ",true,true,function,function",
		"readonly": ",false,false,function,undefined",
	} {
		if got := desc(name); got != want {
			t.Errorf("%s: writable,configurable,enumerable,get,set = %s, want %s", name, got, want)
		}
	}
	if got, want := o.Keys(), []string{"fixed", "acc"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Keys() = %v, want %v", got, want)
	}
	run(t, r, "o.acc = 5")
	if stored != 5 || o.Get("readonly").ToFloat() != 5 {
		t.Errorf("the setter stored %v", stored)
	}
	// A property that is not configurable cannot be defined again.
	var ex *Exception
	if err := o.DefineDataProperty("fixed", valueNumber(9), FlagTrue, FlagTrue, FlagTrue); !errors.As(err, &ex) {
		t.Errorf("defining a fixed property again: err = %v, want an *Exception", err)
	}
}

func TestPrototypes(t *testing.T) {
	r := New()
	proto := run(t, r, "({hello: function () { return 'hello from ' + this.name; }})").(*Object)
	o := r.CreateObject(proto)
	o.Set("name", "o")
	r.Set("o", o)
	if got := run(t, r, "o.hello()").String(); got != "hello from o" {
		t.Errorf("o.hello() = %q", got)
	}
	bare := r.CreateObject(nil)
	r.Set("bare", bare)
	if !run(t, r, "Object.getPrototypeOf(bare) === null").ToBoolean() {
		t.Error("CreateObject(nil) gave an object with a prototype")
	}
	if err := bare.SetPrototype(proto); err != nil {
		t.Fatal(err)
	}
	if !run(t, r, "Object.getPrototypeOf(bare) === Object.getPrototypeOf(o)").ToBoolean() {
		t.Error("SetPrototype did not set the prototype")
	}
	if err := bare.SetPrototype(nil); err != nil {
		t.Fatal(err)
	}
	if !run(t, r, "Object.getPrototypeOf(bare) === null").ToBoolean() {
		t.Error("SetPrototype(nil) left a prototype")
	}
}

func TestClassName(t *testing.T) {
	r := New()
	tests := map[string]string{
		"({})":                             "Object",
		"[]":                               "Array",
		"(function () {})":                 "Function",
		"(class {})":                       "Function",
		"new TypeError('x')":               "Error",
		"new Date(0)":                      "Date",
		"/x/g":                             "RegExp",
		"new Map()":                        "Map",
		"new Set()":                        "Set",
		"new WeakMap()":                    "WeakMap",
		"new WeakSet()":                    "WeakSet",
		"Promise.resolve(1)":               "Promise",
		"new String('s')":                  "String",
		"new Number(1)":                    "Number",
		"new Boolean(false)":               "Boolean",
		"new ArrayBuffer(4)":               "Object",
		"new Uint8Array(4)":                "Object",
		"new DataView(new ArrayBuffer(4))": "Object",
		"Object.create(null)":              "Object",
		"RegExp.prototype":                 "Object",
		"new Proxy([], {})":                "Array",
		// What an object says of itself does not make it another kind.
		"({[Symbol.toStringTag]: 'Map'})":                                    "Object",
		"Object.setPrototypeOf({}, Map.prototype)":                           "Object",
		"Object.defineProperty(new Map(), Symbol.toStringTag, {value: 'X'})": "Map",
		"new (class extends Set {})()":                                       "Set",
	}
	for src, want := range tests {
		if got := run(t, r, src).(*Object).ClassName(); got != want {
			t.Errorf("(%s).ClassName() = %q, want %q", src, got, want)
		}
	}
}

// A page can replace or delete any built-in. The runtime's own operations
// go on as before.
func TestPageCannotBreakTheHelpers(t *testing.T) {
	r := New()
	run(t, r, `(function () {
		var thrower = function () { throw new Error("patched"); };
		var names = Object.getOwnPropertyNames, define = Object.defineProperty;
		var targets = [Object, Reflect, Array, Symbol, JSON, Function.prototype, Object.prototype, Array.prototype,
			Map.prototype, Set.prototype, WeakMap.prototype, WeakSet.prototype, Date.prototype, RegExp.prototype,
			String.prototype, Number.prototype, Boolean.prototype, ArrayBuffer.prototype, Symbol.prototype];
		var props = [];
		for (var i = 0; i < targets.length; i++) {
			var ks = names(targets[i]);
			for (var j = 0; j < ks.length; j++) props.push([targets[i], ks[j]]);
		}
		for (var i = 0; i < props.length; i++) {
			try { define(props[i][0], props[i][1], {value: thrower}); } catch (e) {
				try { define(props[i][0], props[i][1], {get: thrower}); } catch (e) {}
			}
		}
		var g = ["Object", "Reflect", "Proxy", "Symbol", "TypeError", "Error", "Array", "Uint8Array", "String", "Number",
			"Map", "Set", "WeakMap", "WeakSet", "Date", "RegExp", "ArrayBuffer", "Boolean", "Promise"];
		for (var i = 0; i < g.length; i++) globalThis[g[i]] = undefined;
	})()`)
	o := r.NewObject()
	if err := o.DefineDataProperty("a", valueNumber(1), FlagFalse, FlagFalse, FlagTrue); err != nil {
		t.Fatal(err)
	}
	if err := o.DefineAccessorProperty("b", r.ToValue(func(FunctionCall) Value { return valueNumber(2) }), nil, FlagFalse, FlagTrue); err != nil {
		t.Fatal(err)
	}
	if got, want := o.Keys(), []string{"a", "b"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Keys() = %v, want %v", got, want)
	}
	if err := o.SetPrototype(r.CreateObject(nil)); err != nil {
		t.Fatal(err)
	}
	if got := r.NewArray(1, 2).ClassName(); got != "Array" {
		t.Errorf("ClassName of an array = %q", got)
	}
	if got := o.ClassName(); got != "Object" {
		t.Errorf("ClassName = %q", got)
	}
	if got := valueString("s").ToObject(r).ClassName(); got != "String" {
		t.Errorf("ClassName of a boxed string = %q", got)
	}
	ctor := r.ToValue(func(c ConstructorCall) *Object { c.This.Set("made", true); return nil })
	made, err := r.New(ctor, valueNumber(1))
	if err != nil || !made.Get("made").ToBoolean() {
		t.Errorf("New: %v, %v", made, err)
	}
	if got := r.NewTypeError("broken %d", 1).Get("message").String(); got != "broken 1" {
		t.Errorf("NewTypeError message = %q", got)
	}
	if got := r.NewDynamicObject(mapObject{"k": valueNumber(1)}).Get("k"); got.ToInteger() != 1 {
		t.Errorf("a dynamic object's property = %v", got)
	}
	if got := r.NewArrayBuffer([]byte{1, 2, 3}).Bytes(); len(got) != 3 {
		t.Errorf("Bytes() = %v", got)
	}
	sym := NewSymbol("s")
	if err := o.SetSymbol(sym, 1); err != nil || o.GetSymbol(sym) == nil {
		t.Errorf("a symbol property: %v", err)
	}
}

func TestExport(t *testing.T) {
	r := New()
	got := run(t, r, `({n: 1, f: 1.5, s: "s", b: true, u: undefined, z: null, arr: [1, "two", [3]], nested: {deep: {x: -0}}, d: new Date(86400000)})`).Export()
	want := map[string]interface{}{
		"n": int64(1), "f": 1.5, "s": "s", "b": true, "u": nil, "z": nil,
		"arr":    []interface{}{int64(1), "two", []interface{}{int64(3)}},
		"nested": map[string]interface{}{"deep": map[string]interface{}{"x": 0.0}},
		"d":      time.UnixMilli(86400000),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Export() =\n%#v, want\n%#v", got, want)
	}

	// An object that holds itself is nil where it is met again.
	cyc := run(t, r, "var c = {name: 'c', list: []}; c.self = c; c.list.push(c); c").Export().(map[string]interface{})
	if cyc["self"] != nil || cyc["list"].([]interface{})[0] != nil || cyc["name"] != "c" {
		t.Errorf("a cyclic object exported as %#v", cyc)
	}
	// An object held twice, but not inside itself, is exported twice.
	twice := run(t, r, "var leaf = {v: 1}; ({a: leaf, b: leaf})").Export().(map[string]interface{})
	if !reflect.DeepEqual(twice["a"], twice["b"]) || twice["a"] == nil {
		t.Errorf("an object held twice exported as %#v", twice)
	}

	// A length is the script's to say.
	if got := run(t, r, "var big = []; big.length = 4294967295; big").Export(); got != nil {
		t.Errorf("an array of 2^32-1 elements exported as %T", got)
	}
	if got := run(t, r, "var sparse = []; sparse[3] = 1; sparse").Export(); !reflect.DeepEqual(got, []interface{}{nil, nil, nil, int64(1)}) {
		t.Errorf("a sparse array exported as %#v", got)
	}

	if _, ok := run(t, r, "Promise.resolve(1)").Export().(*Promise); !ok {
		t.Error("a promise does not export as a *Promise")
	}
	if ab, ok := run(t, r, "new Uint8Array([1, 2, 3]).buffer").Export().(ArrayBuffer); !ok || !reflect.DeepEqual(ab.Bytes(), []byte{1, 2, 3}) {
		t.Error("an ArrayBuffer does not export as an ArrayBuffer of its bytes")
	}
	fn, ok := run(t, r, "(function (a, b) { return a + b + this.c; })").Export().(func(FunctionCall) Value)
	if !ok {
		t.Fatal("a function does not export as a host function")
	}
	this := r.NewObject()
	this.Set("c", 100)
	if got := fn(FunctionCall{This: this, Arguments: []Value{valueNumber(1), valueNumber(2)}}); got.ToInteger() != 103 {
		t.Errorf("the exported function returned %v", got)
	}

	type opaque struct{ n int }
	val := &opaque{7}
	wrapped := r.ToValue(val).(*Object)
	if wrapped.Export() != val || len(wrapped.Keys()) != 0 {
		t.Error("a Go value does not come back from the object that stands for it")
	}
	r.Set("held", wrapped)
	if run(t, r, "held").Export() != val {
		t.Error("a Go value does not come back through JavaScript")
	}
}

// mapObject is a DynamicObject over a map.
type mapObject map[string]Value

func (m mapObject) Get(key string) Value { return m[key] }
func (m mapObject) Set(key string, v Value) bool {
	if key == "readonly" {
		return false
	}
	m[key] = v
	return true
}
func (m mapObject) Has(key string) bool { _, ok := m[key]; return ok }
func (m mapObject) Delete(key string) bool {
	delete(m, key)
	return true
}
func (m mapObject) Keys() []string {
	var out []string
	for _, k := range []string{"a", "b", "c", "k", "readonly"} {
		if _, ok := m[k]; ok {
			out = append(out, k)
		}
	}
	return out
}

func TestDynamicObject(t *testing.T) {
	r := New()
	m := mapObject{"a": valueNumber(1), "b": valueString("two")}
	o := r.NewDynamicObject(m)
	r.Set("d", o)
	if got := run(t, r, `[d.a, d.b, d.absent, "a" in d, "absent" in d, Object.keys(d).join(), JSON.stringify(d)].join("|")`).String(); got != `1|two||true|false|a,b|{"a":1,"b":"two"}` {
		t.Errorf("reading the object gave %s", got)
	}
	run(t, r, `d.c = 3; delete d.a;`)
	if m["c"].ToInteger() != 3 || m.Has("a") {
		t.Errorf("writing the object left %v", m)
	}
	// A property the object refuses is an error in strict mode, and no
	// more than that.
	if got := run(t, r, `(function () { "use strict"; try { d.readonly = 1; return "set"; } catch (e) { return e.name; } })()`).String(); got != "TypeError" {
		t.Errorf("setting a refused property gave %s", got)
	}
	if got := run(t, r, `d[Symbol.iterator] === undefined && !(Symbol.iterator in d) && "toString" in d && d.hasOwnProperty("b") && !d.hasOwnProperty("toString") && String(d)`).String(); got != "[object Object]" {
		t.Errorf("a symbol of the object gave %s", got)
	}
	if o.Export().(mapObject)["b"].String() != "two" {
		t.Error("Export does not give the DynamicObject back")
	}
	if got := r.ToValue(DynamicObject(m)).(*Object).Get("b").String(); got != "two" {
		t.Errorf("ToValue of a DynamicObject: b = %q", got)
	}
}
