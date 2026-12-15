// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package jsvm

import (
	"fmt"
	"math/big"
	"reflect"
	"sort"

	"github.com/hajimehoshi/ekuma"
)

// toJS gives a value as ekuma's calls take one.
func (r *Runtime) toJS(v Value) any {
	switch x := v.(type) {
	case nil, valueUndefined:
		return ekuma.Undefined
	case valueNull:
		return nil
	case valueNumber:
		return float64(x)
	case valueString:
		return string(x)
	case valueBool:
		return bool(x)
	case *Object:
		if x == nil {
			return nil
		}
		return x.v
	case *Symbol:
		return r.symbolValue(x)
	case valueBigInt:
		return x.n
	}
	panic(fmt.Sprintf("jsvm: a Value of type %T", v))
}

func (r *Runtime) toJSArgs(args []Value) []any {
	out := make([]any, len(args))
	for i, a := range args {
		out[i] = r.toJS(a)
	}
	return out
}

// fromJS gives a value of ekuma's as one of this package's.
func (r *Runtime) fromJS(v ekuma.Value) Value {
	switch v.Type() {
	case ekuma.TypeUndefined:
		return _undefined
	case ekuma.TypeNull:
		return _null
	case ekuma.TypeBoolean:
		return valueBool(v.Bool())
	case ekuma.TypeNumber:
		return valueNumber(v.Float())
	case ekuma.TypeString:
		return valueString(v.String())
	case ekuma.TypeSymbol:
		return &Symbol{r: r, v: v}
	case ekuma.TypeBigInt:
		return valueBigInt{v.BigInt()}
	}
	return r.object(v)
}

// boxed is a primitive as an object.
func (r *Runtime) boxed(v Value) *Object {
	x := r.toJS(v)
	if !r.enter() {
		return r.gone()
	}
	defer r.leave()
	res, err := r.h.toObject.Invoke(r.ctx, x)
	if !r.must(err) {
		return r.gone()
	}
	return r.object(res)
}

// ToValue makes a JavaScript value of a Go value:
//
//   - a Value is itself, and nil is null;
//   - a string, a bool, a number of any kind and a *big.Int are primitives;
//   - a func(FunctionCall) Value is a function and a
//     func(ConstructorCall) *Object a constructor; a function of another
//     signature is a function whose arguments are converted to its
//     parameters and whose error result is thrown;
//   - a slice or an array is a new array of its elements;
//   - a map with string keys is a new object with a property for each key,
//     defined in the order of the keys;
//   - an ArrayBuffer and a *Promise are their objects;
//   - a DynamicObject is an object whose properties are its;
//   - any other value is a new object without properties that stands for
//     it, and whose Export gives it back.
func (r *Runtime) ToValue(i interface{}) Value {
	switch x := i.(type) {
	case nil:
		return _null
	case Value:
		if o, ok := x.(*Object); ok && o == nil {
			return _null
		}
		return x
	case string:
		return valueString(x)
	case bool:
		return valueBool(x)
	case int:
		return valueNumber(x)
	case int64:
		return valueNumber(x)
	case float64:
		return valueNumber(x)
	case func(FunctionCall) Value:
		return r.newFunction("", x)
	case func(ConstructorCall) *Object:
		return r.newConstructor(x)
	case ArrayBuffer:
		if x.o == nil {
			return _null
		}
		return x.o
	case *Promise:
		if x == nil {
			return _null
		}
		return x.o
	case *big.Int:
		return valueBigInt{x}
	case []interface{}:
		return r.NewArray(x...)
	case DynamicObject:
		return r.NewDynamicObject(x)
	}
	rv := reflect.ValueOf(i)
	switch rv.Kind() {
	case reflect.Func:
		return r.reflectFunction(rv)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return valueNumber(rv.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return valueNumber(rv.Uint())
	case reflect.Float32, reflect.Float64:
		return valueNumber(rv.Float())
	case reflect.String:
		return valueString(rv.String())
	case reflect.Bool:
		return valueBool(rv.Bool())
	case reflect.Slice, reflect.Array:
		items := make([]interface{}, rv.Len())
		for j := range items {
			items[j] = rv.Index(j).Interface()
		}
		return r.NewArray(items...)
	case reflect.Map:
		if rv.Type().Key().Kind() == reflect.String {
			return r.objectOfMap(rv)
		}
	case reflect.Pointer:
		if rv.IsNil() {
			return _null
		}
	}
	o := r.NewObject()
	o.goValue = i
	return o
}

func (r *Runtime) objectOfMap(m reflect.Value) *Object {
	keys := m.MapKeys()
	sort.Slice(keys, func(i, j int) bool { return keys[i].String() < keys[j].String() })
	o := r.NewObject()
	for _, k := range keys {
		// A new plain object takes any property.
		_ = o.Set(k.String(), m.MapIndex(k).Interface())
	}
	return o
}

// NewTypeError returns a new TypeError. Its message is the first
// argument, a format, with the others as fmt.Sprintf puts them in.
func (r *Runtime) NewTypeError(args ...interface{}) *Object {
	msg := ""
	if len(args) > 0 {
		format, _ := args[0].(string)
		msg = format
		if len(args) > 1 {
			msg = fmt.Sprintf(format, args[1:]...)
		}
	}
	return r.newError(r.h.typeError, msg)
}

// NewGoError returns a new Error whose message is err's. An *Exception
// that it is thrown as unwraps to err.
func (r *Runtime) NewGoError(err error) *Object {
	o := r.newError(r.h.goError, err.Error())
	o.goValue = err
	return o
}

func (r *Runtime) newError(ctor ekuma.Value, msg string) *Object {
	if !r.enter() {
		return r.gone()
	}
	defer r.leave()
	v, err := ctor.Invoke(r.ctx, msg)
	if r.check(err) != nil {
		return r.gone()
	}
	return r.object(v)
}
