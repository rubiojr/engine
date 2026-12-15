// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package jsvm

import (
	"errors"
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/hajimehoshi/ekuma"
)

// Value is a JavaScript value: undefined, null, a boolean, a number, a
// string, a bigint, a *Symbol or an *Object. A nil Value is no value at
// all, which is what looking up a property that is not there gives.
//
// A string is held as UTF-8: one that came from JavaScript with a
// surrogate that has no pair has U+FFFD in its place.
type Value interface {
	// ToInteger converts to a number and truncates it. NaN is 0.
	ToInteger() int64
	// ToFloat converts to a number.
	ToFloat() float64
	// ToBoolean reports whether the value is truthy.
	ToBoolean() bool
	// String converts to a string, as String(v) does.
	String() string
	// ToObject is the value as an object, as Object(v) gives it. It panics
	// for undefined and null.
	ToObject(*Runtime) *Object
	// SameAs reports whether the two are the same value, as Object.is does.
	SameAs(Value) bool
	// Export converts to a Go value: nil, bool, int64 for a number that is
	// an integer, float64, string, *big.Int, *Symbol, and for an object
	// what Object.Export gives.
	Export() interface{}
}

type (
	valueUndefined struct{}
	valueNull      struct{}
	valueBool      bool
	valueNumber    float64
	valueString    string
	valueBigInt    struct{ n *big.Int }
)

var (
	_undefined Value = valueUndefined{}
	_null      Value = valueNull{}
)

// Undefined returns undefined.
func Undefined() Value { return _undefined }

// Null returns null.
func Null() Value { return _null }

// NaN returns the number NaN.
func NaN() Value { return valueNumber(math.NaN()) }

// IsUndefined reports whether v is undefined.
func IsUndefined(v Value) bool { return v == _undefined }

// IsNull reports whether v is null.
func IsNull(v Value) bool { return v == _null }

// IsNaN reports whether v is the number NaN.
func IsNaN(v Value) bool {
	f, ok := v.(valueNumber)
	return ok && math.IsNaN(float64(f))
}

var errNoObject = errors.New("TypeError: Cannot convert undefined or null to object")

func (valueUndefined) ToInteger() int64          { return 0 }
func (valueUndefined) ToFloat() float64          { return math.NaN() }
func (valueUndefined) ToBoolean() bool           { return false }
func (valueUndefined) String() string            { return "undefined" }
func (valueUndefined) ToObject(*Runtime) *Object { panic(errNoObject) }
func (valueUndefined) SameAs(o Value) bool       { return o == _undefined }
func (valueUndefined) Export() interface{}       { return nil }

func (valueNull) ToInteger() int64          { return 0 }
func (valueNull) ToFloat() float64          { return 0 }
func (valueNull) ToBoolean() bool           { return false }
func (valueNull) String() string            { return "null" }
func (valueNull) ToObject(*Runtime) *Object { panic(errNoObject) }
func (valueNull) SameAs(o Value) bool       { return o == _null }
func (valueNull) Export() interface{}       { return nil }

func (b valueBool) ToInteger() int64 {
	if b {
		return 1
	}
	return 0
}
func (b valueBool) ToFloat() float64            { return float64(b.ToInteger()) }
func (b valueBool) ToBoolean() bool             { return bool(b) }
func (b valueBool) String() string              { return strconv.FormatBool(bool(b)) }
func (b valueBool) ToObject(r *Runtime) *Object { return r.boxed(b) }
func (b valueBool) SameAs(o Value) bool         { return o == Value(b) }
func (b valueBool) Export() interface{}         { return bool(b) }

func (n valueNumber) ToInteger() int64            { return toInteger(float64(n)) }
func (n valueNumber) ToFloat() float64            { return float64(n) }
func (n valueNumber) ToBoolean() bool             { return n != 0 && !math.IsNaN(float64(n)) }
func (n valueNumber) String() string              { return numberToString(float64(n)) }
func (n valueNumber) ToObject(r *Runtime) *Object { return r.boxed(n) }
func (n valueNumber) SameAs(o Value) bool {
	m, ok := o.(valueNumber)
	if !ok {
		return false
	}
	a, b := float64(n), float64(m)
	if math.IsNaN(a) || math.IsNaN(b) {
		return math.IsNaN(a) && math.IsNaN(b)
	}
	return a == b && math.Signbit(a) == math.Signbit(b)
}

// Export gives an int64 for an integer that a float64 holds exactly, other
// than -0, and a float64 for every other number.
func (n valueNumber) Export() interface{} {
	f := float64(n)
	if f == math.Trunc(f) && math.Abs(f) < 1<<53 && !(f == 0 && math.Signbit(f)) {
		return int64(f)
	}
	return f
}

func (s valueString) ToInteger() int64            { return toInteger(stringToNumber(string(s))) }
func (s valueString) ToFloat() float64            { return stringToNumber(string(s)) }
func (s valueString) ToBoolean() bool             { return s != "" }
func (s valueString) String() string              { return string(s) }
func (s valueString) ToObject(r *Runtime) *Object { return r.boxed(s) }
func (s valueString) SameAs(o Value) bool         { return o == Value(s) }
func (s valueString) Export() interface{}         { return string(s) }

func (b valueBigInt) ToInteger() int64 { return b.n.Int64() }
func (b valueBigInt) ToFloat() float64 {
	f, _ := new(big.Float).SetInt(b.n).Float64()
	return f
}
func (b valueBigInt) ToBoolean() bool             { return b.n.Sign() != 0 }
func (b valueBigInt) String() string              { return b.n.String() }
func (b valueBigInt) ToObject(r *Runtime) *Object { return r.boxed(b) }
func (b valueBigInt) SameAs(o Value) bool {
	c, ok := o.(valueBigInt)
	return ok && b.n.Cmp(c.n) == 0
}
func (b valueBigInt) Export() interface{} { return b.n }

// Symbol is a symbol. One made by NewSymbol, and each of the well-known
// ones below, belongs to no runtime: it stands for a symbol of its own in
// every runtime it is used with.
type Symbol struct {
	desc string
	// wellKnown names a property of the Symbol constructor.
	wellKnown string
	// r and v are set for a symbol that came from JavaScript.
	r *Runtime
	v ekuma.Value
}

// The well-known symbols.
var (
	SymIterator    = &Symbol{wellKnown: "iterator"}
	SymToStringTag = &Symbol{wellKnown: "toStringTag"}
)

// NewSymbol returns a symbol with a description.
func NewSymbol(desc string) *Symbol { return &Symbol{desc: desc} }

var errSymbolNumber = errors.New("TypeError: Cannot convert a Symbol value to a number")

// ToInteger panics: a symbol is no number.
func (s *Symbol) ToInteger() int64 { panic(errSymbolNumber) }

// ToFloat panics: a symbol is no number.
func (s *Symbol) ToFloat() float64 { panic(errSymbolNumber) }

// ToBoolean is true.
func (s *Symbol) ToBoolean() bool { return true }

// String describes the symbol, as its toString method does.
func (s *Symbol) String() string {
	switch {
	case s.wellKnown != "":
		return "Symbol(Symbol." + s.wellKnown + ")"
	case s.r != nil:
		return s.r.symbolString(s.v)
	}
	return "Symbol(" + s.desc + ")"
}

// ToObject is the symbol as an object.
func (s *Symbol) ToObject(r *Runtime) *Object { return r.boxed(s) }

// SameAs reports whether o is this symbol.
func (s *Symbol) SameAs(o Value) bool {
	t, ok := o.(*Symbol)
	if !ok {
		return false
	}
	if s == t {
		return true
	}
	if s.r != nil && s.r == t.r {
		return s.v.Equal(t.v)
	}
	// One of them is a symbol of every runtime: compare what it is in the
	// other's.
	r := s.r
	if r == nil {
		r = t.r
	}
	return r != nil && r.symbolValue(s).Equal(r.symbolValue(t))
}

// Export returns the symbol.
func (s *Symbol) Export() interface{} { return s }

// symbolValue is s as a symbol of r.
func (r *Runtime) symbolValue(s *Symbol) ekuma.Value {
	if s.r != nil {
		return s.v
	}
	if v, ok := r.symbols[s]; ok {
		return v
	}
	if !r.enter() {
		return ekuma.Undefined
	}
	defer r.leave()
	var v ekuma.Value
	var err error
	if s.wellKnown != "" {
		v, err = r.h.wellKnown.Invoke(r.ctx, s.wellKnown)
	} else {
		v, err = r.h.symbol.Invoke(r.ctx, s.desc)
	}
	if r.check(err) != nil {
		return ekuma.Undefined
	}
	r.symbols[s] = v
	return v
}

func (r *Runtime) symbolString(v ekuma.Value) string {
	if !r.enter() {
		return "Symbol()"
	}
	defer r.leave()
	s, err := r.h.symbolString.Invoke(r.ctx, v)
	if r.check(err) != nil {
		return "Symbol()"
	}
	return s.String()
}

// toInteger truncates a number, as ToIntegerOrInfinity does, within what
// an int64 holds.
func toInteger(f float64) int64 {
	switch {
	case math.IsNaN(f):
		return 0
	case f >= math.MaxInt64:
		return math.MaxInt64
	case f <= math.MinInt64:
		return math.MinInt64
	}
	return int64(f)
}

// numberToString is Number::toString for radix 10.
func numberToString(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	case f == 0:
		return "0"
	}
	if a := math.Abs(f); a >= 1e-6 && a < 1e21 {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	// Go writes 1e+21 and 1.5e-07, JavaScript 1e+21 and 1.5e-7.
	s := strconv.FormatFloat(f, 'e', -1, 64)
	mant, exp, _ := strings.Cut(s, "e")
	sign := exp[:1]
	return mant + "e" + sign + strings.TrimLeft(exp[1:], "0")
}

// isJSSpace reports whether c is WhiteSpace or a LineTerminator.
func isJSSpace(c rune) bool {
	switch c {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return c >= 0x2000 && c <= 0x200A
}

// stringToNumber is StringToNumber.
func stringToNumber(s string) float64 {
	s = strings.TrimFunc(s, isJSSpace)
	if s == "" {
		return 0
	}
	if len(s) > 2 && s[0] == '0' {
		base := 0
		switch s[1] {
		case 'x', 'X':
			base = 16
		case 'o', 'O':
			base = 8
		case 'b', 'B':
			base = 2
		}
		if base != 0 {
			return digitsToNumber(s[2:], base)
		}
	}
	switch s {
	case "Infinity", "+Infinity":
		return math.Inf(1)
	case "-Infinity":
		return math.Inf(-1)
	}
	// What is left for ParseFloat is a decimal literal: it takes more,
	// such as inf, 0x1p-2 and 1_000.
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c == '.' || c == 'e' || c == 'E' || c == '+' || c == '-') {
			return math.NaN()
		}
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return math.NaN()
	}
	return f
}

func digitsToNumber(s string, base int) float64 {
	n, ok := new(big.Int).SetString(s, base)
	if !ok || s[0] == '+' || s[0] == '-' || strings.Contains(s, "_") {
		return math.NaN()
	}
	f, _ := new(big.Float).SetInt(n).Float64()
	return f
}
