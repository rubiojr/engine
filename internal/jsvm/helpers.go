// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package jsvm

import (
	"context"

	"github.com/hajimehoshi/ekuma"
)

// helpers are JavaScript functions for what ekuma's host API has no call
// for: property descriptors, key lists, prototypes, constructors.
type helpers struct {
	defineData, defineAccessor              ekuma.Value
	keys, has, setProto, getProto, create   ekuma.Value
	toString, toNumber, toObject, className ekuma.Value
	constructor, construct, proxy, forOf    ekuma.Value
	typeError, goError                      ekuma.Value
	bytes, isArrayBuffer, dateTime          ekuma.Value
	symbol, wellKnown, symbolString         ekuma.Value
}

// helpersSource is evaluated once in each runtime, before any script of a
// page. It keeps the built-in functions it uses in variables of its own:
// what a page does to the global objects later does not reach it.
const helpersSource = `(function() {
  "use strict";
  var O = Object, R = Reflect, A = Array, S = Symbol, Str = String, Num = Number, P = Proxy,
      TE = TypeError, E = Error, U8 = Uint8Array;
  var defineProperty = O.defineProperty, apply = R.apply, isArray = A.isArray,
      getDesc = O.getOwnPropertyDescriptor, create = O.create, construct = R.construct, rGet = R.get, rHas = R.has;
  // brand returns a test for the objects that f, a method or a getter of a
  // built-in class, takes as its receiver.
  function brand(f, arg) {
    return function(o) { try { apply(f, o, [arg]); return true; } catch (e) { return false; } };
  }
  var isMap = brand(getDesc(Map.prototype, "size").get),
      isSet = brand(getDesc(Set.prototype, "size").get),
      isWeakMap = brand(WeakMap.prototype.has, {}),
      isWeakSet = brand(WeakSet.prototype.has, {}),
      isDate = brand(Date.prototype.getTime),
      isRegExp = brand(getDesc(RegExp.prototype, "source").get),
      isBuffer = brand(getDesc(ArrayBuffer.prototype, "byteLength").get),
      isStringObject = brand(Str.prototype.valueOf),
      isNumberObject = brand(Num.prototype.valueOf),
      isBooleanObject = brand(Boolean.prototype.valueOf),
      isError = E.isError || function(o) { return o instanceof E; },
      getTime = Date.prototype.getTime, regExpProto = RegExp.prototype,
      symbolToString = S.prototype.toString;
  return {
    // A flag is 0 for the default, 1 for false and 2 for true.
    defineData: function(o, k, v, w, c, e) {
      var d = {value: v};
      if (w) d.writable = w === 2;
      if (c) d.configurable = c === 2;
      if (e) d.enumerable = e === 2;
      defineProperty(o, k, d);
    },
    defineAccessor: function(o, k, g, s, c, e) {
      var d = {};
      if (g !== null) d.get = g;
      if (s !== null) d.set = s;
      if (c) d.configurable = c === 2;
      if (e) d.enumerable = e === 2;
      defineProperty(o, k, d);
    },
    keys: O.keys,
    has: function(o, k) { return k in o; },
    setProto: O.setPrototypeOf,
    getProto: O.getPrototypeOf,
    create: create,
    toString: function(v) { return Str(v); },
    toNumber: function(v) { return Num(v); },
    toObject: function(v) { return O(v); },
    className: function(o) {
      if (typeof o === "function") return "Function";
      if (isArray(o)) return "Array";
      if (isError(o)) return "Error";
      if (isDate(o)) return "Date";
      if (o !== regExpProto && isRegExp(o)) return "RegExp";
      if (isMap(o)) return "Map";
      if (isSet(o)) return "Set";
      if (isWeakMap(o)) return "WeakMap";
      if (isWeakSet(o)) return "WeakSet";
      if (isStringObject(o)) return "String";
      if (isNumberObject(o)) return "Number";
      if (isBooleanObject(o)) return "Boolean";
      return "Object";
    },
    // constructor makes a constructor of a Go function, which takes the
    // new target as its first argument and the new object as its receiver.
    // What the Go function returns replaces the new object, if it is one.
    constructor: function(go) {
      var F = function() {
        var self = new.target ? this : create(F.prototype);
        var n = arguments.length, args = new A(n + 1);
        args[0] = new.target || F;
        for (var i = 0; i < n; i++) args[i + 1] = arguments[i];
        var r = apply(go, self, args);
        return (r !== null && (typeof r === "object" || typeof r === "function")) ? r : self;
      };
      return F;
    },
    construct: function(f, newTarget, args) {
      return newTarget ? construct(f, args, newTarget) : construct(f, args);
    },
    // proxy makes an object whose string-keyed properties are Go's. What
    // Go has no property for is looked up as in a plain object, so the
    // object has the methods of Object.prototype.
    proxy: function(get, set, has, del, keys) {
      return new P({}, {
        get: function(t, k, receiver) {
          if (typeof k !== "symbol") {
            var v = get(k);
            if (v !== undefined || has(k)) return v;
          }
          return rGet(t, k, receiver);
        },
        set: function(t, k, v) { return typeof k === "symbol" ? false : set(k, v); },
        has: function(t, k) { return (typeof k !== "symbol" && has(k)) || rHas(t, k); },
        deleteProperty: function(t, k) { return typeof k === "symbol" ? true : del(k); },
        ownKeys: function() { return keys(); },
        getOwnPropertyDescriptor: function(t, k) {
          if (typeof k === "symbol" || !has(k)) return undefined;
          return {value: get(k), writable: true, enumerable: true, configurable: true};
        }
      });
    },
    forOf: function(iterable, step) { for (var x of iterable) { if (!step(x)) break; } },
    typeError: function(m) { return new TE(m); },
    goError: function(m) { return new E(m); },
    bytes: function(b) { return new U8(b); },
    isArrayBuffer: isBuffer,
    dateTime: function(o) { return isDate(o) ? apply(getTime, o, []) : undefined; },
    symbol: function(d) { return S(d); },
    wellKnown: function(n) { return S[n]; },
    symbolString: function(s) { return apply(symbolToString, s, []); }
  };
})()`

// newHelpers evaluates helpersSource in a new VM. That cannot fail: a
// failure is a fault of this package, and panics.
func newHelpers(ctx context.Context, vm *ekuma.VM) helpers {
	script, err := vm.ParseScript(ctx, "<jsvm>", helpersSource)
	if err != nil {
		panic(err)
	}
	obj, err := script.Evaluate(ctx)
	if err != nil {
		panic(err)
	}
	var h helpers
	for name, dst := range map[string]*ekuma.Value{
		"defineData": &h.defineData, "defineAccessor": &h.defineAccessor,
		"keys": &h.keys, "has": &h.has, "setProto": &h.setProto, "getProto": &h.getProto, "create": &h.create,
		"toString": &h.toString, "toNumber": &h.toNumber, "toObject": &h.toObject, "className": &h.className,
		"constructor": &h.constructor, "construct": &h.construct, "proxy": &h.proxy, "forOf": &h.forOf,
		"typeError": &h.typeError, "goError": &h.goError,
		"bytes": &h.bytes, "isArrayBuffer": &h.isArrayBuffer, "dateTime": &h.dateTime,
		"symbol": &h.symbol, "wellKnown": &h.wellKnown, "symbolString": &h.symbolString,
	} {
		v, err := obj.Get(ctx, name)
		if err != nil || v.Type() != ekuma.TypeFunction {
			panic("jsvm: no helper " + name)
		}
		*dst = v
	}
	return h
}
