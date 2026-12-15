// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package jsvm

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/hajimehoshi/ekuma"
)

// FunctionCall is a call of a host function.
type FunctionCall struct {
	This      Value
	Arguments []Value
}

// Argument returns the argument at idx, or Undefined if the call has
// fewer.
func (f FunctionCall) Argument(idx int) Value {
	if idx < len(f.Arguments) {
		return f.Arguments[idx]
	}
	return _undefined
}

// ConstructorCall is a call of a host constructor. This is the new
// object, whose prototype is that of NewTarget. A constructor that is
// called without new gets an object of its own prototype, and itself as
// NewTarget.
type ConstructorCall struct {
	This      *Object
	Arguments []Value
	NewTarget *Object
}

// Argument returns the argument at idx, or Undefined if the call has
// fewer.
func (f ConstructorCall) Argument(idx int) Value {
	if idx < len(f.Arguments) {
		return f.Arguments[idx]
	}
	return _undefined
}

// Callable calls a JavaScript function. What the function throws is an
// *Exception, and a call that is stopped an *InterruptedError.
type Callable func(this Value, args ...Value) (Value, error)

// Constructor calls a JavaScript function as new does, with newTarget as
// new.target, or the function itself if newTarget is nil.
type Constructor func(newTarget *Object, args ...Value) (*Object, error)

// host makes a function of ekuma's of one of this package's. A panic must
// not cross ekuma, which takes no call after one: what f panics with is
// thrown in JavaScript instead.
func (r *Runtime) host(f func(FunctionCall) Value) ekuma.Func {
	return func(_ context.Context, this ekuma.Value, args []ekuma.Value) (res any, err error) {
		call := FunctionCall{This: r.fromJS(this), Arguments: make([]Value, len(args))}
		for i, a := range args {
			call.Arguments[i] = r.fromJS(a)
		}
		r.hostDepth++
		mark := len(r.bufs)
		defer func() {
			p := recover()
			r.hostDepth--
			r.flushBuffers(mark)
			if p != nil {
				res, err = nil, r.thrown(p)
			}
		}()
		return r.toJS(f(call)), nil
	}
}

// thrown is the error that makes ekuma throw what a host function
// panicked with.
func (r *Runtime) thrown(p interface{}) error {
	switch x := p.(type) {
	case *Exception:
		return r.scriptError(x.val)
	case Value:
		return r.scriptError(x)
	case error:
		return x
	}
	return fmt.Errorf("%v", p)
}

func (r *Runtime) scriptError(v Value) (err error) {
	// A value of another runtime is not one to throw in this one.
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("%v", p)
		}
	}()
	return &ekuma.ScriptError{Value: r.vm.ValueOf(r.toJS(v))}
}

func (r *Runtime) newFunction(name string, f func(FunctionCall) Value) *Object {
	if !r.enter() {
		return r.gone()
	}
	defer r.leave()
	o := r.object(r.vm.FuncOf(name, r.host(f)))
	o.fn = f
	return o
}

func (r *Runtime) newConstructor(f func(ConstructorCall) *Object) *Object {
	if !r.enter() {
		return r.gone()
	}
	defer r.leave()
	construct := r.vm.FuncOf("", r.host(func(c FunctionCall) Value {
		this, _ := c.This.(*Object)
		newTarget, _ := c.Argument(0).(*Object)
		var args []Value
		if len(c.Arguments) > 1 {
			args = c.Arguments[1:]
		}
		if res := f(ConstructorCall{This: this, Arguments: args, NewTarget: newTarget}); res != nil {
			return res
		}
		return _undefined
	}))
	v, err := r.h.constructor.Invoke(r.ctx, construct)
	if !r.must(err) {
		return r.gone()
	}
	return r.object(v)
}

// function is the object, a function, as a host function.
func (o *Object) function() func(FunctionCall) Value {
	if o.fn != nil {
		return o.fn
	}
	return func(c FunctionCall) Value {
		f, _ := AssertFunction(o)
		v, err := f(c.This, c.Arguments...)
		if err != nil {
			panic(err)
		}
		return v
	}
}

// AssertFunction returns v as a function that Go can call, if it is a
// function.
func AssertFunction(v Value) (Callable, bool) {
	o, ok := v.(*Object)
	if !ok || o == nil || o.v.Type() != ekuma.TypeFunction {
		return nil, false
	}
	r := o.r
	return func(this Value, args ...Value) (Value, error) {
		if err := r.enterRun(); err != nil {
			return nil, err
		}
		defer r.leave()
		jsArgs := r.toJSArgs(args)
		receiver := ekuma.Undefined
		if this != nil {
			receiver = r.vm.ValueOf(r.toJS(this))
		}
		res, err := o.v.InvokeWithThis(r.ctx, receiver, jsArgs...)
		if err = r.check(err); err != nil {
			return nil, err
		}
		return r.fromJS(res), nil
	}, true
}

// AssertConstructor returns v as a constructor that Go can call, if it is
// a function.
func AssertConstructor(v Value) (Constructor, bool) {
	o, ok := v.(*Object)
	if !ok || o == nil || o.v.Type() != ekuma.TypeFunction {
		return nil, false
	}
	r := o.r
	return func(newTarget *Object, args ...Value) (*Object, error) {
		var nt any
		if newTarget != nil {
			nt = newTarget.v
		}
		if err := r.enterRun(); err != nil {
			return nil, err
		}
		defer r.leave()
		jsArgs := r.toJSArgs(args)
		res, err := r.h.construct.Invoke(r.ctx, o.v, nt, jsArgs)
		if err = r.check(err); err != nil {
			return nil, err
		}
		return r.object(res), nil
	}, true
}

// New calls construct as the new operator does.
func (r *Runtime) New(construct Value, args ...Value) (*Object, error) {
	c, ok := AssertConstructor(construct)
	if !ok {
		return nil, errors.New("TypeError: not a constructor")
	}
	return c(nil, args...)
}

// ForOf iterates over iterable as a for-of loop does, calling step with
// each value until it returns false. It panics with an *Exception if
// iterable is not one, or if iterating throws.
func (r *Runtime) ForOf(iterable Value, step func(Value) bool) {
	if !r.enter() {
		return
	}
	defer r.leave()
	it := r.toJS(iterable)
	f := r.vm.FuncOf("", r.host(func(c FunctionCall) Value { return valueBool(step(c.Argument(0))) }))
	_, err := r.h.forOf.Invoke(r.ctx, it, f)
	r.must(err)
}

// DynamicObject is an object whose properties Go computes when they are
// read. Its property names are strings: it has no symbols.
type DynamicObject interface {
	// Get returns the property called key, or nil if there is none.
	Get(key string) Value
	// Set sets the property and reports whether it could.
	Set(key string, val Value) bool
	// Has reports whether there is a property called key.
	Has(key string) bool
	// Delete deletes the property and reports whether it could.
	Delete(key string) bool
	// Keys returns the names of the properties.
	Keys() []string
}

// NewDynamicObject returns an object whose properties are d's. Export
// gives d back.
func (r *Runtime) NewDynamicObject(d DynamicObject) *Object {
	if !r.enter() {
		return r.gone()
	}
	defer r.leave()
	fn := func(f func(FunctionCall) Value) ekuma.Value { return r.vm.FuncOf("", r.host(f)) }
	get := fn(func(c FunctionCall) Value {
		if v := d.Get(c.Argument(0).String()); v != nil {
			return v
		}
		return _undefined
	})
	set := fn(func(c FunctionCall) Value { return valueBool(d.Set(c.Argument(0).String(), c.Argument(1))) })
	has := fn(func(c FunctionCall) Value { return valueBool(d.Has(c.Argument(0).String())) })
	del := fn(func(c FunctionCall) Value { return valueBool(d.Delete(c.Argument(0).String())) })
	keys := fn(func(FunctionCall) Value { return r.ToValue(d.Keys()) })
	v, err := r.h.proxy.Invoke(r.ctx, get, set, has, del, keys)
	if !r.must(err) {
		return r.gone()
	}
	o := r.object(v)
	o.goValue = d
	return o
}

var (
	typeValue = reflect.TypeOf((*Value)(nil)).Elem()
	typeCall  = reflect.TypeOf(FunctionCall{})
	typeError = reflect.TypeOf((*error)(nil)).Elem()
)

// reflectFunction makes a host function of a Go function of any
// signature. An argument is converted to the type of its parameter, a
// FunctionCall parameter gets the call, an error result is thrown, and
// the first other result is returned.
func (r *Runtime) reflectFunction(fv reflect.Value) *Object {
	t := fv.Type()
	return r.newFunction("", func(c FunctionCall) Value {
		in := make([]reflect.Value, 0, t.NumIn())
		for i := 0; i < t.NumIn(); i++ {
			pt := t.In(i)
			switch {
			case t.IsVariadic() && i == t.NumIn()-1:
				for j := i; j < len(c.Arguments); j++ {
					in = append(in, exportTo(c.Arguments[j], pt.Elem()))
				}
			case pt == typeCall:
				in = append(in, reflect.ValueOf(c))
			default:
				in = append(in, exportTo(c.Argument(i), pt))
			}
		}
		out := fv.Call(in)
		if n := len(out); n > 0 && t.Out(n-1) == typeError {
			if err, _ := out[n-1].Interface().(error); err != nil {
				panic(r.NewGoError(err))
			}
			out = out[:n-1]
		}
		if len(out) == 0 {
			return _undefined
		}
		return r.ToValue(out[0].Interface())
	})
}

// exportTo converts an argument to the type of a parameter. A value that
// does not convert is the zero value of the type.
func exportTo(v Value, t reflect.Type) reflect.Value {
	if t == typeValue {
		return reflect.ValueOf(&v).Elem()
	}
	switch t.Kind() {
	case reflect.String:
		return reflect.ValueOf(v.String()).Convert(t)
	case reflect.Bool:
		return reflect.ValueOf(v.ToBoolean()).Convert(t)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return reflect.ValueOf(v.ToInteger()).Convert(t)
	case reflect.Float32, reflect.Float64:
		return reflect.ValueOf(v.ToFloat()).Convert(t)
	}
	if o, ok := v.(*Object); ok && reflect.TypeOf(o).AssignableTo(t) {
		return reflect.ValueOf(o)
	}
	if x := v.Export(); x != nil && reflect.TypeOf(x).AssignableTo(t) {
		return reflect.ValueOf(x)
	}
	return reflect.Zero(t)
}
