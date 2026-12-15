// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package jsvm

import (
	"math"
	"math/big"
	"math/rand"
	"strconv"
	"testing"
)

// run evaluates src and fails the test if it throws.
func run(t *testing.T, r *Runtime, src string) Value {
	t.Helper()
	v, err := r.RunString(src)
	if err != nil {
		t.Fatalf("%s: %v", src, err)
	}
	return v
}

func TestPrimitives(t *testing.T) {
	r := New()
	tests := []struct {
		src     string
		str     string
		float   float64
		integer int64
		truthy  bool
		export  interface{}
	}{
		{"undefined", "undefined", math.NaN(), 0, false, nil},
		{"null", "null", 0, 0, false, nil},
		{"true", "true", 1, 1, true, true},
		{"false", "false", 0, 0, false, false},
		{"42", "42", 42, 42, true, int64(42)},
		{"-1.5", "-1.5", -1.5, -1, true, -1.5},
		{"0", "0", 0, 0, false, int64(0)},
		{"NaN", "NaN", math.NaN(), 0, false, math.NaN()},
		{"Infinity", "Infinity", math.Inf(1), math.MaxInt64, true, math.Inf(1)},
		{"2**53", "9007199254740992", 1 << 53, 1 << 53, true, float64(1 << 53)},
		{"''", "", 0, 0, false, ""},
		{"' 12 '", " 12 ", 12, 12, true, " 12 "},
		{"'abc'", "abc", math.NaN(), 0, true, "abc"},
		{"'héllo ✓'", "héllo ✓", math.NaN(), 0, true, "héllo ✓"},
		{"10n", "10", 10, 10, true, big.NewInt(10)},
		{"0n", "0", 0, 0, false, big.NewInt(0)},
	}
	same := func(a, b float64) bool { return a == b || math.IsNaN(a) && math.IsNaN(b) }
	for _, tt := range tests {
		t.Run(tt.src, func(t *testing.T) {
			v := run(t, r, tt.src)
			if got := v.String(); got != tt.str {
				t.Errorf("String() = %q, want %q", got, tt.str)
			}
			if got := v.ToFloat(); !same(got, tt.float) {
				t.Errorf("ToFloat() = %v, want %v", got, tt.float)
			}
			if got := v.ToInteger(); got != tt.integer {
				t.Errorf("ToInteger() = %v, want %v", got, tt.integer)
			}
			if got := v.ToBoolean(); got != tt.truthy {
				t.Errorf("ToBoolean() = %v, want %v", got, tt.truthy)
			}
			switch want := tt.export.(type) {
			case float64:
				if got, ok := v.Export().(float64); !ok || !same(got, want) {
					t.Errorf("Export() = %#v, want %#v", v.Export(), want)
				}
			case *big.Int:
				if got, ok := v.Export().(*big.Int); !ok || got.Cmp(want) != 0 {
					t.Errorf("Export() = %#v, want %v", v.Export(), want)
				}
			default:
				if got := v.Export(); got != tt.export {
					t.Errorf("Export() = %#v, want %#v", got, tt.export)
				}
			}
			if !v.SameAs(run(t, r, tt.src)) {
				t.Error("the value is not the same as itself")
			}
		})
	}
	if !IsUndefined(run(t, r, "void 0")) || !IsNull(run(t, r, "null")) || !IsNaN(run(t, r, "0/0")) || !IsNaN(NaN()) {
		t.Error("IsUndefined, IsNull or IsNaN does not know its value")
	}
	if IsUndefined(Null()) || IsNull(Undefined()) || IsNaN(run(t, r, "1")) || IsNaN(run(t, r, "'NaN'")) {
		t.Error("IsUndefined, IsNull or IsNaN takes another value for its own")
	}
}

func TestSameAsIsObjectIs(t *testing.T) {
	r := New()
	tests := []struct {
		a, b string
		want bool
	}{
		{"0", "-0", false},
		{"NaN", "NaN", true},
		{"1", "1", true},
		{"1", "'1'", false},
		{"null", "undefined", false},
		{"'a'", "'a'", true},
		{"1n", "1n", true},
		{"1n", "1", false},
		{"true", "1", false},
		{"({})", "({})", false},
		{"globalThis", "globalThis", true},
		{"Symbol.iterator", "Symbol.iterator", true},
		{"Symbol('a')", "Symbol('a')", false},
		{"Symbol.for('a')", "Symbol.for('a')", true},
	}
	for _, tt := range tests {
		a, b := run(t, r, tt.a), run(t, r, tt.b)
		if got := a.SameAs(b); got != tt.want {
			t.Errorf("(%s).SameAs(%s) = %v, want %v", tt.a, tt.b, got, tt.want)
		}
		if want := run(t, r, "Object.is("+tt.a+", "+tt.b+")").ToBoolean(); want != tt.want {
			t.Errorf("Object.is(%s, %s) = %v: the test's own expectation is wrong", tt.a, tt.b, want)
		}
	}
}

// The conversions between numbers and strings are done in Go, where the
// value is: they have to give what the VM itself gives.
func TestNumberToStringIsTheVMs(t *testing.T) {
	r := New()
	str, _ := AssertFunction(run(t, r, "(function (x) { return String(x); })"))
	nums := []float64{0, math.Copysign(0, -1), 1, -1, 0.1, 1.5, 123456789, 1e21, 1e-7, 1.5e-7, 1e20, 1e-6, 123e-20, 5e-324,
		math.MaxFloat64, math.SmallestNonzeroFloat64, 1 << 53, 1<<53 + 2, 0.000001234, 1e300, -1e-300, 4.35, 100, 1e15, 1e16, 123456789012345680000}
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 2000; i++ {
		nums = append(nums, math.Float64frombits(rng.Uint64()), rng.NormFloat64()*math.Pow(10, float64(rng.Intn(60)-30)), float64(rng.Int63n(1<<40)))
	}
	for _, f := range nums {
		if math.IsNaN(f) {
			continue
		}
		want, err := str(Undefined(), valueNumber(f))
		if err != nil {
			t.Fatal(err)
		}
		if got := numberToString(f); got != want.String() {
			t.Errorf("numberToString(%s) = %q, the VM says %q", strconv.FormatFloat(f, 'g', -1, 64), got, want)
		}
	}
}

func TestStringToNumberIsTheVMs(t *testing.T) {
	r := New()
	num, _ := AssertFunction(run(t, r, "(function (s) { return Number(s); })"))
	strs := []string{"", " ", "0", "-0", "12", " 12\n", string(rune(0xA0)) + "12" + string(rune(0xFEFF)), "1.5", ".5", "5.", "+5", "-5", "1e3", "1E3", "1e+3", "1e-3", "1e",
		"e3", ".", "+", "-", "Infinity", "-Infinity", "+Infinity", "infinity", "inf", "Inf", "NaN", "nan", "0x1f", "0X1F", "0xg", "0x",
		"-0x1f", "+0x1f", "0b101", "0B11", "0b2", "0o17", "0O7", "0o8", "017", "1_000", "0x1_0", "1,000", "12px", "1 2", "0x1p-2", "1e400",
		"-1e400", "1e-400", "0xffffffffffffffffffff", "9007199254740993", "١٢", "true", "null", "1n", "--1", "1.2.3", "0.1e1", "00.5", string(rune(0x200B)) + "1"}
	for _, s := range strs {
		want, err := num(Undefined(), valueString(s))
		if err != nil {
			t.Fatal(err)
		}
		got, w := stringToNumber(s), want.ToFloat()
		if !(got == w && math.Signbit(got) == math.Signbit(w) || math.IsNaN(got) && math.IsNaN(w)) {
			t.Errorf("stringToNumber(%q) = %v, the VM says %v", s, got, w)
		}
	}
}

func TestToObjectBoxesPrimitives(t *testing.T) {
	r := New()
	for src, class := range map[string]string{"'s'": "String", "1": "Number", "true": "Boolean"} {
		o := run(t, r, src).ToObject(r)
		if got := o.ClassName(); got != class {
			t.Errorf("(%s).ToObject().ClassName() = %q, want %q", src, got, class)
		}
		if got := o.String(); got != run(t, r, src).String() {
			t.Errorf("(%s).ToObject().String() = %q", src, got)
		}
	}
	for _, v := range []Value{Undefined(), Null()} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%v.ToObject() did not panic", v)
				}
			}()
			v.ToObject(r)
		}()
	}
}

func TestSymbols(t *testing.T) {
	a, b := New(), New()
	key := NewSymbol("key")
	for _, r := range []*Runtime{a, b} {
		o := r.NewObject()
		if o.GetSymbol(key) != nil {
			t.Fatal("a new object has the symbol")
		}
		if err := o.SetSymbol(key, 7); err != nil {
			t.Fatal(err)
		}
		if got := o.GetSymbol(key); got == nil || got.ToInteger() != 7 {
			t.Errorf("GetSymbol = %v, want 7", got)
		}
		if len(o.Keys()) != 0 {
			t.Errorf("a symbol is among the keys: %v", o.Keys())
		}
		// The symbol is one symbol in a runtime, however often it is used.
		r.Set("o", o)
		if n := run(t, r, "Object.getOwnPropertySymbols(o).length").ToInteger(); n != 1 {
			t.Errorf("the object has %d symbols, want 1", n)
		}
		if got := run(t, r, "Object.getOwnPropertySymbols(o)[0]"); !got.SameAs(key) || !key.SameAs(got) {
			t.Error("the symbol JavaScript sees is not the one Go set")
		}
		if got := run(t, r, "Object.getOwnPropertySymbols(o)[0]").String(); got != "Symbol(key)" {
			t.Errorf("String() = %q", got)
		}
		if err := o.DefineDataPropertySymbol(SymToStringTag, valueString("Thing"), FlagFalse, FlagFalse, FlagFalse); err != nil {
			t.Fatal(err)
		}
		if got := run(t, r, "Object.prototype.toString.call(o)").String(); got != "[object Thing]" {
			t.Errorf("toString = %q", got)
		}
		if !run(t, r, "Symbol.toStringTag").SameAs(SymToStringTag) || run(t, r, "Symbol.iterator").SameAs(SymToStringTag) {
			t.Error("a well-known symbol is not itself")
		}
	}
	if key.String() != "Symbol(key)" || SymIterator.String() != "Symbol(Symbol.iterator)" || !key.ToBoolean() || key.Export() != key {
		t.Error("a symbol does not describe itself")
	}
	if key.SameAs(NewSymbol("key")) {
		t.Error("two symbols with one description are the same")
	}
}
