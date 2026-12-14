// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package dom

import (
	"reflect"
	"strings"
	"testing"
)

// TestAttrOrder pins the order of an element's attributes: the source's for
// a parsed element, then first-set order, which is what a browser's
// attributes collection and its serialization keep. Attr alone is a map.
func TestAttrOrder(t *testing.T) {
	nodes, err := ParseFragment(`<a title="t" href="/x" class="c" id="i">x</a>`)
	if err != nil || len(nodes) != 1 {
		t.Fatalf("ParseFragment: %v, %d nodes", err, len(nodes))
	}
	a := nodes[0]
	if got, want := a.AttrNames(), []string{"title", "href", "class", "id"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("parsed order = %v, want %v", got, want)
	}
	if got, want := OuterHTML(a), `<a title="t" href="/x" class="c" id="i">x</a>`; got != want {
		t.Errorf("OuterHTML = %s, want %s", got, want)
	}

	a.SetAttr("href", "/y") // an existing name keeps its place
	a.SetAttr("rel", "nofollow")
	if got, want := a.AttrNames(), []string{"title", "href", "class", "id", "rel"}; !reflect.DeepEqual(got, want) {
		t.Errorf("after SetAttr = %v, want %v", got, want)
	}

	delete(a.Attr, "title") // removed behind SetAttr's back
	a.Attr["zeta"] = "1"    // written behind SetAttr's back: sorted, at the end
	a.Attr["alpha"] = "2"
	if got, want := a.AttrNames(), []string{"href", "class", "id", "rel", "alpha", "zeta"}; !reflect.DeepEqual(got, want) {
		t.Errorf("after direct writes = %v, want %v", got, want)
	}

	// A removed name that comes back goes after the recorded names, not to
	// the place it had.
	a.SetAttr("title", "again")
	if got, want := a.AttrNames(), []string{"href", "class", "id", "rel", "title", "alpha", "zeta"}; !reflect.DeepEqual(got, want) {
		t.Errorf("after re-adding = %v, want %v", got, want)
	}

	if got := NewElement("p").AttrNames(); got != nil {
		t.Errorf("no attributes: AttrNames = %v, want nil", got)
	}
}

// TestParseDoctype pins the doctype a parsed document keeps.
func TestParseDoctype(t *testing.T) {
	cases := []struct {
		src  string
		want *Doctype
	}{
		{`<!DOCTYPE html><p>x`, &Doctype{Name: "html"}},
		{`<!DOCTYPE HTML PUBLIC "-//W3C//DTD HTML 4.01//EN" "http://www.w3.org/TR/html4/strict.dtd"><p>x`,
			&Doctype{Name: "html", PublicID: "-//W3C//DTD HTML 4.01//EN", SystemID: "http://www.w3.org/TR/html4/strict.dtd"}},
		{`<p>x`, nil},
	}
	for _, c := range cases {
		root, err := Parse(c.src)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(root.Doctype, c.want) {
			t.Errorf("Parse(%q).Doctype = %+v, want %+v", c.src, root.Doctype, c.want)
		}
		if root.Quirks != (c.want == nil) {
			t.Errorf("Parse(%q).Quirks = %v", c.src, root.Quirks)
		}
	}
}

// TestAttrOrderFormattingElements pins the source order of a formatting
// element's attributes, which golang.org/x/net/html sorts away: a link's
// attributes come out as they were written, on a parsed document, on a
// fragment, and on the copies the parser makes of a misnested element.
func TestAttrOrderFormattingElements(t *testing.T) {
	const want = `<a title="t" href="/x" class="c" id="i">x</a>`
	nodes, err := ParseFragment(want)
	if err != nil {
		t.Fatal(err)
	}
	if got := OuterHTML(nodes[0]); got != want {
		t.Errorf("fragment: got %s, want %s", got, want)
	}

	root, err := Parse(`<!doctype html><body><p><b id="z" class="y" title="one">bold<p>split</b> <i data-b="2" data-a="1">i</i> <a href="/x">one attr</a>`)
	if err != nil {
		t.Fatal(err)
	}
	got := OuterHTML(Find(root, "body"))
	for _, piece := range []string{`<b id="z" class="y" title="one">bold</b>`, `<p><b id="z" class="y" title="one">split</b>`, `<i data-b="2" data-a="1">i</i>`} {
		if !strings.Contains(got, piece) {
			t.Errorf("document: %s\nlacks %s", got, piece)
		}
	}
}

// TestAttrPrefixKeepsNamespacedNames checks that an SVG attribute written
// with a namespace prefix is found by its local name and written back whole.
func TestAttrPrefixKeepsNamespacedNames(t *testing.T) {
	root, err := Parse(`<svg xmlns:xlink="http://www.w3.org/1999/xlink"><use xlink:href="#a" width="1"/></svg>`)
	if err != nil {
		t.Fatal(err)
	}
	use := Find(root, "use")
	if use == nil {
		t.Fatal("no <use>")
	}
	if got := use.Attr["href"]; got != "#a" {
		t.Fatalf("href = %q, want the xlink:href value", got)
	}
	if got := use.AttrName("href"); got != "xlink:href" {
		t.Errorf("AttrName(href) = %q, want xlink:href", got)
	}
	if got := use.AttrName("width"); got != "width" {
		t.Errorf("AttrName(width) = %q, want width", got)
	}
	out := OuterHTML(Find(root, "svg"))
	for _, want := range []string{`xmlns:xlink="http://www.w3.org/1999/xlink"`, `xlink:href="#a"`} {
		if !strings.Contains(out, want) {
			t.Errorf("serialized %q lacks %s", out, want)
		}
	}
}
