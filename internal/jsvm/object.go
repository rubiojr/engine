// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package jsvm

import (
	"math"
	"time"

	"github.com/hajimehoshi/ekuma"
)

// Object is a JavaScript object. There is one for each object a runtime
// has handed to Go, so two of them are the same object if and only if they
// are the same pointer.
type Object struct {
	r *Runtime
	v ekuma.Value
	// goValue is the Go value the object stands for, which Export gives
	// back: what ToValue wrapped, the error of NewGoError, a DynamicObject.
	goValue interface{}
	// fn is the host function the object is.
	fn      func(FunctionCall) Value
	promise *Promise
	// buf is the memory of an ArrayBuffer that NewArrayBuffer made.
	buf   []byte
	goBuf bool
}

// Flag is one of the attributes of a property being defined.
type Flag int

// FlagNotSet leaves an attribute as it is, or false for a new property.
const (
	FlagNotSet Flag = iota
	FlagFalse
	FlagTrue
)

// maxExportLength is the longest array that Export converts.
const maxExportLength = 1 << 24

// object returns the *Object of a JavaScript object, which the object
// itself keeps as its host data.
func (r *Runtime) object(v ekuma.Value) *Object {
	if o, ok := v.HostData().(*Object); ok {
		return o
	}
	o := &Object{r: r, v: v}
	v.SetHostData(o)
	return o
}

// gone is the object a stopped runtime gives where it has to give one.
func (r *Runtime) gone() *Object { return &Object{r: r} }

// NewObject returns a new plain object.
func (r *Runtime) NewObject() *Object {
	if !r.enter() {
		return r.gone()
	}
	defer r.leave()
	return r.object(r.vm.ValueOf(map[string]any{}))
}

// CreateObject returns a new object whose prototype is proto, or that has
// none if proto is nil.
func (r *Runtime) CreateObject(proto *Object) *Object {
	if !r.enter() {
		return r.gone()
	}
	defer r.leave()
	var p any
	if proto != nil {
		p = proto.v
	}
	v, err := r.h.create.Invoke(r.ctx, p)
	if !r.must(err) {
		return r.gone()
	}
	return r.object(v)
}

// NewArray returns a new array of ToValue of each item.
func (r *Runtime) NewArray(items ...interface{}) *Object {
	vals := make([]any, len(items))
	for i, it := range items {
		vals[i] = r.toJS(r.ToValue(it))
	}
	if !r.enter() {
		return r.gone()
	}
	defer r.leave()
	return r.object(r.vm.ValueOf(vals))
}

// Get returns the property called name, the object's own or one of its
// prototypes'. It returns nil if there is none, and Undefined for one
// whose value is undefined. It panics with an *Exception if a getter
// throws.
func (o *Object) Get(name string) Value {
	r := o.r
	if !r.enter() {
		return nil
	}
	defer r.leave()
	v, err := o.v.Get(r.ctx, name)
	if !r.must(err) {
		return nil
	}
	if v.IsUndefined() {
		in, err := r.h.has.Invoke(r.ctx, o.v, name)
		if !r.must(err) || !in.Truthy() {
			return nil
		}
	}
	return r.fromJS(v)
}

// GetSymbol is Get for a property that a symbol names. A property whose
// value is undefined is nil too.
func (o *Object) GetSymbol(s *Symbol) Value {
	r := o.r
	key := r.symbolValue(s)
	if !r.enter() {
		return nil
	}
	defer r.leave()
	v, err := o.v.GetWithValueKey(r.ctx, key)
	if !r.must(err) || v.IsUndefined() {
		return nil
	}
	return r.fromJS(v)
}

// Set assigns ToValue(value) to the property called name, as an
// assignment in strict mode does. A setter that throws, or a property that
// cannot be written, is an *Exception.
func (o *Object) Set(name string, value interface{}) error {
	r := o.r
	x := r.toJS(r.ToValue(value))
	if !r.enter() {
		return r.interrupted()
	}
	defer r.leave()
	return r.check(o.v.Set(r.ctx, name, x))
}

// SetSymbol is Set for a property that a symbol names.
func (o *Object) SetSymbol(s *Symbol, value interface{}) error {
	r := o.r
	key, x := r.symbolValue(s), r.toJS(r.ToValue(value))
	if !r.enter() {
		return r.interrupted()
	}
	defer r.leave()
	return r.check(o.v.SetWithValueKey(r.ctx, key, x))
}

// Delete deletes the property called name, as the delete operator does in
// strict mode.
func (o *Object) Delete(name string) error {
	r := o.r
	if !r.enter() {
		return r.interrupted()
	}
	defer r.leave()
	return r.check(o.v.Delete(r.ctx, name))
}

// invoke calls a helper for its effect.
func (r *Runtime) invoke(h ekuma.Value, args ...any) error {
	if !r.enter() {
		return r.interrupted()
	}
	defer r.leave()
	_, err := h.Invoke(r.ctx, args...)
	return r.check(err)
}

// DefineDataProperty defines a property with a value, as
// Object.defineProperty does.
func (o *Object) DefineDataProperty(name string, value Value, writable, configurable, enumerable Flag) error {
	return o.r.invoke(o.r.h.defineData, o.v, name, o.r.toJS(value), int(writable), int(configurable), int(enumerable))
}

// DefineDataPropertySymbol is DefineDataProperty for a property that a
// symbol names.
func (o *Object) DefineDataPropertySymbol(name *Symbol, value Value, writable, configurable, enumerable Flag) error {
	return o.r.invoke(o.r.h.defineData, o.v, o.r.symbolValue(name), o.r.toJS(value), int(writable), int(configurable), int(enumerable))
}

// DefineAccessorProperty defines a property with a getter, a setter or
// both, as Object.defineProperty does. A nil getter or setter is none.
func (o *Object) DefineAccessorProperty(name string, getter, setter Value, configurable, enumerable Flag) error {
	return o.r.invoke(o.r.h.defineAccessor, o.v, name, o.r.accessor(getter), o.r.accessor(setter), int(configurable), int(enumerable))
}

func (r *Runtime) accessor(v Value) any {
	if v == nil || v == _undefined || v == _null {
		return nil
	}
	return r.toJS(v)
}

// Keys returns the names of the object's own enumerable properties, as
// Object.keys does.
func (o *Object) Keys() []string {
	r := o.r
	if !r.enter() {
		return nil
	}
	defer r.leave()
	arr, err := r.h.keys.Invoke(r.ctx, o.v)
	if !r.must(err) {
		return nil
	}
	n, err := arr.Get(r.ctx, "length")
	if !r.must(err) {
		return nil
	}
	out := make([]string, n.Int())
	for i := range out {
		k, err := arr.Index(r.ctx, i)
		if !r.must(err) {
			return nil
		}
		out[i] = k.String()
	}
	return out
}

// SetPrototype sets the object's prototype, or takes it away if proto is
// nil.
func (o *Object) SetPrototype(proto *Object) error {
	var p any
	if proto != nil {
		p = proto.v
	}
	return o.r.invoke(o.r.h.setProto, o.v, p)
}

// call calls a helper with the object and returns what it gives.
func (o *Object) call(h ekuma.Value) (ekuma.Value, bool) {
	r := o.r
	if !r.enter() {
		return ekuma.Undefined, false
	}
	defer r.leave()
	v, err := h.Invoke(r.ctx, o.v)
	if !r.must(err) {
		return ekuma.Undefined, false
	}
	return v, true
}

// ClassName tells what kind of object this is: Function, Array, Error,
// Date, RegExp, Map, Set, WeakMap, WeakSet, Promise, String, Number or
// Boolean, and Object for every other, an ArrayBuffer and a typed array
// among them. It goes by what the object is, not by its prototype or its
// Symbol.toStringTag.
func (o *Object) ClassName() string {
	if o.r.stopped.Load() {
		return "Object"
	}
	if o.v.IsPromise() {
		return "Promise"
	}
	if v, ok := o.call(o.r.h.className); ok {
		return v.String()
	}
	return "Object"
}

// String converts the object to a string. It panics with an *Exception if
// the conversion throws.
func (o *Object) String() string {
	if v, ok := o.call(o.r.h.toString); ok {
		return v.String()
	}
	return ""
}

// ToFloat converts the object to a number. It panics with an *Exception
// if the conversion throws.
func (o *Object) ToFloat() float64 {
	if v, ok := o.call(o.r.h.toNumber); ok {
		return v.Float()
	}
	return math.NaN()
}

// ToInteger is ToFloat, truncated.
func (o *Object) ToInteger() int64 { return toInteger(o.ToFloat()) }

// ToBoolean is true: every object is truthy.
func (o *Object) ToBoolean() bool { return true }

// ToObject returns the object.
func (o *Object) ToObject(*Runtime) *Object { return o }

// SameAs reports whether v is this object.
func (o *Object) SameAs(v Value) bool {
	p, ok := v.(*Object)
	return ok && p == o
}

// Export converts the object to a Go value:
//
//   - the Go value it was made of by ToValue or NewGoError, if it was;
//   - a *Promise for a promise and an ArrayBuffer for an ArrayBuffer;
//   - a func(FunctionCall) Value for a function;
//   - a []interface{} for an array and a time.Time for a Date;
//   - for every other object a map[string]interface{} of its own
//     enumerable properties.
//
// The elements of an array and the properties of an object are exported
// in turn. An object met again inside itself is nil, and so is an array
// of more than maxExportLength elements: its length is the script's to
// say, and may be all the memory there is.
func (o *Object) Export() interface{} { return o.export(map[*Object]bool{}) }

func (o *Object) export(seen map[*Object]bool) interface{} {
	switch {
	case o.goValue != nil:
		return o.goValue
	case o.promise != nil:
		return o.promise
	case o.goBuf:
		return ArrayBuffer{o}
	}
	r := o.r
	if r.stopped.Load() {
		return nil
	}
	if o.v.Type() == ekuma.TypeFunction {
		return o.function()
	}
	if o.v.IsPromise() {
		return r.promiseOf(o)
	}
	if v, ok := o.call(r.h.isArrayBuffer); ok && v.Truthy() {
		return ArrayBuffer{o}
	}
	if v, ok := o.call(r.h.dateTime); ok && !v.IsUndefined() {
		return time.UnixMilli(int64(v.Float()))
	}
	if seen[o] {
		return nil
	}
	seen[o] = true
	defer delete(seen, o)
	exp := func(v Value) interface{} {
		switch x := v.(type) {
		case nil:
			return nil
		case *Object:
			return x.export(seen)
		}
		return v.Export()
	}
	if o.ClassName() == "Array" {
		n := o.Get("length").ToInteger()
		if n > maxExportLength {
			return nil
		}
		out := make([]interface{}, n)
		for i := range out {
			out[i] = exp(o.index(i))
		}
		return out
	}
	out := map[string]interface{}{}
	for _, k := range o.Keys() {
		out[k] = exp(o.Get(k))
	}
	return out
}

// index returns the element i of an array, or nil.
func (o *Object) index(i int) Value {
	r := o.r
	if !r.enter() {
		return nil
	}
	defer r.leave()
	v, err := o.v.Index(r.ctx, i)
	if !r.must(err) {
		return nil
	}
	return r.fromJS(v)
}
