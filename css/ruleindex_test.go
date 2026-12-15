// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package css

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/go-webengine/engine/dom"
)

func indexOf(t *testing.T, src string) []Rule {
	t.Helper()
	return ParseStylesheet(src)
}

func TestRuleIndexBucketsBySubjectKey(t *testing.T) {
	rules := indexOf(t, `
		#main { color: red }
		.card { color: green }
		div { color: blue }
		* { color: black }
		:root { color: white }
		.card p { color: gray }
		.a.b { color: pink }
	`)
	ix := buildRuleIndex(rules)
	if !reflect.DeepEqual(ix.byID["main"], []int{0}) {
		t.Errorf("byID[main] = %v, want [0]", ix.byID["main"])
	}
	if !reflect.DeepEqual(ix.byClass["card"], []int{1}) {
		t.Errorf("byClass[card] = %v, want [1] (`.card p` keys on its subject p, not .card)", ix.byClass["card"])
	}
	if !reflect.DeepEqual(ix.byTag["div"], []int{2}) {
		t.Errorf("byTag[div] = %v, want [2]", ix.byTag["div"])
	}
	// `*` has no key, so it must be tested for every element; `:root` only
	// for the root element.
	if !reflect.DeepEqual(ix.always, []int{3}) {
		t.Errorf("always = %v, want [3] (the universal subject)", ix.always)
	}
	if !reflect.DeepEqual(ix.root, []int{4}) {
		t.Errorf("root = %v, want [4] (the :root subject)", ix.root)
	}
	if !reflect.DeepEqual(ix.byTag["p"], []int{5}) {
		t.Errorf("byTag[p] = %v, want [5]: `.card p` keys on its subject p, not its ancestor .card", ix.byTag["p"])
	}
}

func TestRuleIndexCandidatesAreSortedAndDeduped(t *testing.T) {
	rules := indexOf(t, `
		.x, .y { color: red }
		div.x { color: blue }
		* { color: black }
	`)
	ix := buildRuleIndex(rules)
	n := &dom.Node{Type: dom.Element, Tag: "div", Attr: map[string]string{"class": "x y", "id": ""}}
	got := ix.candidates(n)
	if !reflect.DeepEqual(got, []int{0, 1, 2}) {
		t.Errorf("candidates = %v, want [0 1 2] (sorted, the .x,.y rule once, universal included)", got)
	}
}

func TestRuleIndexCandidatesIncludeIDAndTag(t *testing.T) {
	rules := indexOf(t, `
		#hero { color: red }
		section { color: blue }
		.other { color: green }
	`)
	ix := buildRuleIndex(rules)
	n := &dom.Node{Type: dom.Element, Tag: "section", Attr: map[string]string{"id": "hero"}}
	if got := ix.candidates(n); !reflect.DeepEqual(got, []int{0, 1}) {
		t.Errorf("candidates = %v, want [0 1]", got)
	}
}

// BenchmarkRuleIndexCandidates is this fix's own before/after baseline
// (round 197, no engine# — performance only, no behaviour change):
// profiling a real render (pkg.go.dev/net/http, tailwindcss.com, single
// core) found this function at 7% of this engine's own sampled CPU, called
// once per element in the whole document. Mirrors Tailwind's own compiled
// stylesheet scale (hundreds of class-keyed rules, most elements carrying
// several utility classes) rather than a handful of toy rules, since the
// fix is specifically about avoiding repeated slice-growth reallocation —
// invisible at a tiny scale, real at this one. `go test -bench
// RuleIndexCandidates -benchmem` shows the fix winning on every axis
// against the original nil-start version: 153.6ns/120B/4 allocs ->
// 116.1ns/96B/2 allocs (see candidates' own doc comment for why a cheap
// head-start beat an exactly-sized allocation, which measured SLOWER
// despite fewer allocations).
func BenchmarkRuleIndexCandidates(b *testing.B) {
	var sb strings.Builder
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&sb, ".u%d{color:red}", i)
	}
	ix := buildRuleIndex(ParseStylesheet(sb.String()))
	n := &dom.Node{Type: dom.Element, Tag: "div", Attr: map[string]string{
		"class": "u1 u2 u3 u4 u5 u6 u7 u8",
	}}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ix.candidates(n)
	}
}

func TestRuleIndexEmptySelectorAndHostSubjectAreAlways(t *testing.T) {
	ix := &ruleIndex{byID: map[string][]int{}, byClass: map[string][]int{}, byTag: map[string][]int{}}
	ix.add(7, Selector{})
	ix.add(8, Selector{parts: []compound{{Host: true}}})
	ix.add(9, Selector{parts: []compound{{Part: "x"}}})
	if !reflect.DeepEqual(ix.always, []int{7, 8, 9}) {
		t.Errorf("always = %v, want [7 8 9]", ix.always)
	}
}

// A rule whose subject is only an attribute selector is a candidate for the
// elements that have the attribute, one whose subject is :root for the root
// element, and one whose subject is :hover or its kind for none.
func TestRuleIndexAttributeRootAndDynamicSubjects(t *testing.T) {
	rules := indexOf(t, `
		[hidden] { display: none }
		[data-x="1"] { color: red }
		:root { color: white }
		:hover { color: blue }
		a:hover { color: blue }
	`)
	ix := buildRuleIndex(rules)
	if len(ix.always) != 0 {
		t.Errorf("always = %v, want none", ix.always)
	}
	root, err := dom.Parse(`<html><body><p hidden></p><i data-x="1"></i><a></a></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	find := func(tag string) *dom.Node {
		var hit *dom.Node
		var walk func(*dom.Node)
		walk = func(n *dom.Node) {
			if n.Type == dom.Element && n.Tag == tag {
				hit = n
			}
			for _, c := range n.Children {
				walk(c)
			}
		}
		walk(root)
		if hit == nil {
			t.Fatalf("no <%s>", tag)
		}
		return hit
	}
	for tag, want := range map[string][]int{"html": {2}, "p": {0}, "i": {1}, "a": nil, "body": nil} {
		if got := ix.candidates(find(tag)); !slices.Equal(got, want) {
			t.Errorf("candidates(<%s>) = %v, want %v", tag, got, want)
		}
	}
}

// The rules of a sheet are parsed once for a medium and again for another.
func TestParsedSheetIsCachedByMedium(t *testing.T) {
	src := `p { color: red } @media (min-width: 900px) { p { color: blue } }`
	narrow, wide := Media{Type: "screen", Width: 400, Scale: 1}, Media{Type: "screen", Width: 1200, Scale: 1}
	a, b := parsedSheet(src, narrow), parsedSheet(src, narrow)
	if len(a) == 0 || &a[0] != &b[0] {
		t.Error("the same sheet and medium were parsed twice")
	}
	if !reflect.DeepEqual(a, ParseStylesheetMedia(src, narrow)) {
		t.Error("cached rules differ from a fresh parse")
	}
	if w := parsedSheet(src, wide); len(w) == len(a) {
		t.Errorf("a wider medium got the narrow one's %d rules", len(a))
	}
	for i := range sheetCacheSize + 8 {
		parsedSheet(fmt.Sprintf("p { top: %dpx }", i), narrow)
	}
	if n := len(sheetCache.m); n != sheetCacheSize {
		t.Errorf("cache holds %d sheets, want %d", n, sheetCacheSize)
	}
}
