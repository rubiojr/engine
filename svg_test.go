// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package engine

import (
	"context"
	"fmt"
	"image"
	"strings"
	"testing"

	"github.com/go-webengine/engine/css"
	"github.com/go-webengine/engine/dom"
)

// --- looksLikeSVG ---------------------------------------------------------

func TestLooksLikeSVG(t *testing.T) {
	cases := []struct {
		name string
		data string
		src  string
		want bool
	}{
		{"extension", "", "/logo.svg", true},
		{"extension with query", "", "/logo.svg?v=2#x", true},
		{"data mime", "", "data:image/svg+xml,<svg/>", true},
		{"content sniff", "<?xml version='1.0'?>\n<SVG viewBox='0 0 1 1'></SVG>", "/x", true},
		{"png bytes not svg", "\x89PNG\r\n\x1a\n", "/logo.png", false},
		{"large non-svg head truncated", strings.Repeat("x", 2048), "/blob", false},
		{"large svg found in head", "<svg " + strings.Repeat("x", 2048), "/blob", true},
		{"empty", "", "/logo", false},
	}
	for _, c := range cases {
		if got := looksLikeSVG([]byte(c.data), c.src); got != c.want {
			t.Errorf("%s: looksLikeSVG=%v want %v", c.name, got, c.want)
		}
	}
}

// --- attrDim --------------------------------------------------------------

func TestAttrDim(t *testing.T) {
	el := &dom.Node{Type: dom.Element, Tag: "svg", Attr: map[string]string{
		"width":  "60",
		"height": "48px",
		"pct":    "50%",
		"bad":    "auto",
		"neg":    "-3",
		"zero":   "0px",
	}}
	cases := map[string]int{
		"width":   60,
		"height":  48,
		"pct":     0,
		"bad":     0,
		"neg":     0,
		"zero":    0,
		"missing": 0,
	}
	for name, want := range cases {
		if got := attrDim(el, name); got != want {
			t.Errorf("attrDim(%q)=%d want %d", name, got, want)
		}
	}
}

// --- usedSize -------------------------------------------------------------

func TestUsedSize(t *testing.T) {
	e := New()
	cases := []struct {
		name         string
		st           *css.Style
		attrW, attrH int
		iw, ih, vpW  int
		wantW, wantH int
	}{
		{"intrinsic only", nil, 0, 0, 40, 20, 1024, 40, 20},
		{"attr both", nil, 60, 30, 40, 20, 1024, 60, 30},
		{"attr width derives height", nil, 80, 0, 40, 20, 1024, 80, 40},
		{"attr height derives width", nil, 0, 30, 40, 20, 1024, 60, 30},
		{"css overrides attr", &css.Style{Width: css.Length{Px: 100}, Height: css.Length{Px: 50}}, 60, 30, 40, 20, 1024, 100, 50},
		{"viewport clamp", nil, 0, 0, 2000, 1000, 1024, 1024, 512},
		{"viewport clamp wide-short floors height to 1", nil, 0, 0, 4000, 1, 1024, 1024, 1},
	}
	for _, c := range cases {
		w, h := e.usedSize(c.st, c.attrW, c.attrH, c.iw, c.ih, c.vpW)
		if w != c.wantW || h != c.wantH {
			t.Errorf("%s: got (%d,%d) want (%d,%d)", c.name, w, h, c.wantW, c.wantH)
		}
	}
}

// --- serializeSVG ---------------------------------------------------------

func TestSerializeSVG(t *testing.T) {
	// Build an <svg> subtree the way the DOM would hold it: tag/attr names
	// lowercased, attribute values preserved.
	svg := &dom.Node{Type: dom.Element, Tag: "svg", Attr: map[string]string{
		"viewbox": "0 0 10 10", "width": "10",
	}}
	lg := &dom.Node{Type: dom.Element, Tag: "lineargradient", Attr: map[string]string{
		"id": "g", "gradientunits": "userSpaceOnUse",
	}, Parent: svg}
	rect := &dom.Node{Type: dom.Element, Tag: "rect", Attr: map[string]string{
		"fill": "url(#g)", "data-note": `a<b&"c`,
	}, Parent: svg}
	svg.Children = []*dom.Node{lg, rect}

	out := serializeSVG(svg, nil)

	// Mixed-case names restored: XML reads them case-sensitively.
	for _, want := range []string{"viewBox=", "<linearGradient", "gradientUnits=", `xmlns="http://www.w3.org/2000/svg"`} {
		if !strings.Contains(out, want) {
			t.Errorf("serializeSVG missing %q in:\n%s", want, out)
		}
	}
	// Attribute values are XML-escaped.
	if !strings.Contains(out, "a&lt;b&amp;&quot;c") {
		t.Errorf("serializeSVG did not escape attribute value:\n%s", out)
	}
	// Attributes are emitted in sorted order (deterministic): within <rect> the
	// "data-note" attr precedes "fill".
	if i, j := strings.Index(out, "data-note="), strings.Index(out, "fill="); i < 0 || j < 0 || i > j {
		t.Errorf("attributes not in sorted order:\n%s", out)
	}
	// The serialised text is a document svgSize reads.
	if _, _, ok := New().svgSize([]byte(out), nil, 0, 0, 1024); !ok {
		t.Errorf("serialised SVG has no size:\n%s", out)
	}
}

func TestSerializeSVGCSSFillOverridesAttribute(t *testing.T) {
	// A path with NO fill attribute at all (the common Tailwind
	// `class="fill-*"` idiom, confirmed live on tailwindcss.com's nav icons)
	// picks up the CSS-resolved colour; a path that ALREADY carries its own
	// fill attribute has it overridden by a set CSS value, and a path with no
	// computed style entry at all (sm has no entry for it) is left untouched.
	svg := &dom.Node{Type: dom.Element, Tag: "svg", Attr: map[string]string{"viewbox": "0 0 10 10"}}
	noAttr := &dom.Node{Type: dom.Element, Tag: "path", Attr: map[string]string{"d": "M0 0"}, Parent: svg}
	hasAttr := &dom.Node{Type: dom.Element, Tag: "path", Attr: map[string]string{"d": "M0 0", "fill": "red"}, Parent: svg}
	untouched := &dom.Node{Type: dom.Element, Tag: "path", Attr: map[string]string{"d": "M0 0", "fill": "purple"}, Parent: svg}
	noneCase := &dom.Node{Type: dom.Element, Tag: "path", Attr: map[string]string{"d": "M0 0", "fill": "red"}, Parent: svg}
	svg.Children = []*dom.Node{noAttr, hasAttr, untouched, noneCase}

	sm := css.StyleMap{
		noAttr:   {Fill: css.Color{R: 0x1e, G: 0x90, B: 0xff, A: 0xff}, FillSet: true},
		hasAttr:  {Fill: css.Color{R: 0x00, G: 0xff, B: 0x00, A: 0xff}, FillSet: true},
		noneCase: {FillNone: true},
	}
	out := serializeSVG(svg, sm)

	if !strings.Contains(out, `d="M0 0" fill="#1e90ff"`) {
		t.Errorf("CSS fill not added to a path with no attribute:\n%s", out)
	}
	if !strings.Contains(out, `d="M0 0" fill="#00ff00"`) {
		t.Errorf("CSS fill did not override the path's own fill attribute:\n%s", out)
	}
	if !strings.Contains(out, `fill="purple"`) {
		t.Errorf("a path absent from sm should keep its own attribute untouched:\n%s", out)
	}
	if !strings.Contains(out, `fill="none"`) {
		t.Errorf("FillNone should emit fill=\"none\":\n%s", out)
	}
}

func TestSerializeSVGEscapesText(t *testing.T) {
	// The svg already declares xmlns (so the serialiser does not add another),
	// and a "greater-than" appears in both an attribute value and text.
	svg := &dom.Node{Type: dom.Element, Tag: "svg", Attr: map[string]string{
		"viewbox": "0 0 1 1", "xmlns": "http://www.w3.org/2000/svg", "data-x": "a>b",
	}}
	txt := &dom.Node{Type: dom.Text, Text: "x < y & z > w", Parent: svg}
	// A non element/text node child is skipped by the serialiser.
	doc := &dom.Node{Type: dom.Document, Parent: svg}
	svg.Children = []*dom.Node{txt, doc}
	out := serializeSVG(svg, nil)
	if !strings.Contains(out, "x &lt; y &amp; z &gt; w") {
		t.Errorf("text not escaped: %s", out)
	}
	if !strings.Contains(out, `data-x="a&gt;b"`) {
		t.Errorf("attr '>' not escaped: %s", out)
	}
	if strings.Count(out, "xmlns=") != 1 {
		t.Errorf("xmlns should not be duplicated: %s", out)
	}
}

// --- svgIntrinsic ---------------------------------------------------------

func TestSVGIntrinsic(t *testing.T) {
	const ns = `xmlns="http://www.w3.org/2000/svg"`
	cases := []struct {
		name, svg string
		w, h      int
		ok        bool
	}{
		// The root's own px size is the intrinsic size; the viewBox is only
		// its coordinate system. The go.dev icon case: 16x16, not 568x501.
		{"own size over a large viewBox", `<svg ` + ns + ` width="16" height="16" viewBox="0 0 568 501"><rect/></svg>`, 16, 16, true},
		{"px unit and unitless", `<svg ` + ns + ` width="40px" height="30"><rect/></svg>`, 40, 30, true},
		// One own axis derives the other from the viewBox's ratio.
		{"width only", `<svg ` + ns + ` width="30" viewBox="0 0 40 20"/>`, 30, 15, true},
		{"height only", `<svg ` + ns + ` height="10" viewBox="0 0 40 20"/>`, 20, 10, true},
		// A length that is not px is no fixed size: the viewBox stands in.
		{"percent and em", `<svg ` + ns + ` width="100%" height="1.33em" viewBox="0 0 10 12"/>`, 10, 12, true},
		{"points", `<svg ` + ns + ` width="489pt" height="153.4pt" viewBox="0 0 489 153.4"/>`, 489, 153, true},
		{"viewBox with commas", `<svg ` + ns + ` viewBox="0,0, 24 ,36"/>`, 24, 36, true},
		{"fractions round", `<svg ` + ns + ` viewBox="0 0 23.6 9.4"/>`, 24, 9, true},
		// The root decides: a nested <svg> has its own viewport.
		{"nested svg", `<svg ` + ns + ` viewBox="0 0 100 50"><svg width="9" height="9" viewBox="0 0 9 9"/></svg>`, 100, 50, true},
		{"xml declaration and comment first", `<?xml version="1.0" encoding="UTF-8"?><!-- c --><svg ` + ns + ` viewBox="0 0 7 8"/>`, 7, 8, true},
		{"declared latin-1", "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><svg " + ns + " viewBox=\"0 0 7 8\"><title>caf\xe9</title></svg>", 7, 8, true},
		// A broken viewBox counts as none.
		{"own size, zero viewBox", `<svg ` + ns + ` width="20" height="10" viewBox="0 0 0 0"/>`, 20, 10, true},
		{"own size, three-number viewBox", `<svg ` + ns + ` width="20" height="10" viewBox="0 0 5"/>`, 20, 10, true},

		{"no size at all", `<svg ` + ns + `><rect/></svg>`, 0, 0, false},
		{"width only, no viewBox", `<svg ` + ns + ` width="20"><rect/></svg>`, 0, 0, false},
		{"negative viewBox size", `<svg ` + ns + ` viewBox="0 0 -5 10"/>`, 0, 0, false},
		{"viewBox of words", `<svg ` + ns + ` viewBox="a b c d"/>`, 0, 0, false},
		{"infinite viewBox", `<svg ` + ns + ` viewBox="0 0 Inf Inf"/>`, 0, 0, false},
		{"lowercase viewbox", `<svg ` + ns + ` viewbox="0 0 5 5"/>`, 0, 0, false},
		{"not XML", `not svg <<<`, 0, 0, false},
		{"empty", ``, 0, 0, false},
		{"only a comment", `<!-- nothing -->`, 0, 0, false},
		{"root is not svg", `<html><svg viewBox="0 0 5 5"/></html>`, 0, 0, false},
		{"unclosed element", `<svg ` + ns + ` viewBox="0 0 5 5"><g>`, 0, 0, false},
		{"syntax error after the root", `<svg ` + ns + ` viewBox="0 0 5 5"><rect x=1/></svg>`, 0, 0, false},
		{"unknown encoding", `<?xml version="1.0" encoding="x-nope"?><svg ` + ns + ` viewBox="0 0 5 5"/>`, 0, 0, false},
	}
	for _, c := range cases {
		w, h, ok := svgIntrinsic([]byte(c.svg))
		if w != c.w || h != c.h || ok != c.ok {
			t.Errorf("%s: got %dx%d ok=%v, want %dx%d ok=%v", c.name, w, h, ok, c.w, c.h, c.ok)
		}
	}
}

// A document that once sent the SVG rasteriser into unbounded recursion (a
// <use> that names its own ancestor) and one that grew exponentially (each
// level used twice by the next) are only read for their size now.
func TestSVGIntrinsicIgnoresWhatTheDrawingDoes(t *testing.T) {
	cycle := `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 10 10"><defs><g id="a"><use href="#a"/></g></defs><use href="#a"/></svg>`
	if w, h, ok := svgIntrinsic([]byte(cycle)); !ok || w != 10 || h != 10 {
		t.Errorf("self-referencing <use>: got %dx%d ok=%v, want 10x10", w, h, ok)
	}
	var sb strings.Builder
	sb.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><defs><g id="l0"><rect width="1" height="1"/></g>`)
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&sb, `<g id="l%d"><use href="#l%d"/><use href="#l%d"/></g>`, i, i-1, i-1)
	}
	sb.WriteString(`</defs><use href="#l40"/></svg>`)
	if w, h, ok := svgIntrinsic([]byte(sb.String())); !ok || w != 10 || h != 10 {
		t.Errorf("40 doubling levels of <use>: got %dx%d ok=%v, want 10x10", w, h, ok)
	}
}

// paintSVGsRed makes the bitmap standing for every SVG solid red for the rest
// of the test, so that the box an SVG was laid out in shows in the painted
// page.
func paintSVGsRed(t *testing.T) {
	t.Helper()
	svgStandIn = func(w, h int) image.Image {
		img := svgBlank(w, h).(*image.RGBA)
		for i := 0; i < len(img.Pix); i += 4 {
			img.Pix[i], img.Pix[i+3] = 0xff, 0xff
		}
		return img
	}
	t.Cleanup(func() { svgStandIn = svgBlank })
}

// --- svgSize, svgBlank ----------------------------------------------------

func TestSVGSizeHoldsEachAxisToMaxDim(t *testing.T) {
	e := New()
	svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100000 50"><rect/></svg>`
	w, h, ok := e.svgSize([]byte(svg), nil, 0, 0, 0)
	if !ok || w != maxSVGDim || h != 50 {
		t.Errorf("got %dx%d ok=%v, want %dx50", w, h, ok, maxSVGDim)
	}
	// The element's own width and height attributes come before the
	// document's size.
	if w, h, ok := e.svgSize([]byte(svg), nil, 60, 30, 1024); !ok || w != 60 || h != 30 {
		t.Errorf("with attributes: got %dx%d ok=%v, want 60x30", w, h, ok)
	}
	if _, _, ok := e.svgSize([]byte(`<svg/>`), nil, 60, 30, 1024); ok {
		t.Error("a document with no intrinsic size was given one")
	}
}

func TestSVGBlank(t *testing.T) {
	// Within the budget the bitmap has the size asked for, and no pixels.
	img := svgBlank(64, 32)
	if b := img.Bounds(); b.Dx() != 64 || b.Dy() != 32 {
		t.Errorf("bounds = %v, want 64x32", b)
	}
	for _, p := range img.(*image.RGBA).Pix {
		if p != 0 {
			t.Fatal("the blank bitmap has a pixel")
		}
	}
	if b := svgBlank(500, 500).Bounds(); b.Dx() != 500 || b.Dy() != 500 {
		t.Errorf("a bitmap of exactly the budget was reduced to %v", b)
	}
	// Past it the bitmap shrinks and keeps the ratio.
	b := svgBlank(maxSVGDim, maxSVGDim/2).Bounds()
	if area := b.Dx() * b.Dy(); area > maxSVGBlankPixels+b.Dx()+b.Dy() {
		t.Errorf("bitmap of %v is past the budget of %d pixels", b, maxSVGBlankPixels)
	}
	if b.Dx() != 2*b.Dy() && b.Dx() != 2*b.Dy()+1 && b.Dx() != 2*b.Dy()-1 {
		t.Errorf("bitmap of %v lost the 2:1 ratio", b)
	}
	if b := svgBlank(maxSVGDim, 1).Bounds(); b.Dx() < 1 || b.Dy() != 1 {
		t.Errorf("a one-pixel-high bitmap came out as %v", b)
	}
}

// --- decodeDataURI percent-decode -----------------------------------------

func TestDecodeDataURISVG(t *testing.T) {
	// Non-base64, percent-encoded SVG payload must be percent-decoded.
	uri := "data:image/svg+xml,%3Csvg%3E%3C/svg%3E"
	b, ok := decodeDataURI(uri)
	if !ok || string(b) != "<svg></svg>" {
		t.Errorf("percent decode: ok=%v got %q", ok, string(b))
	}
	// Base64 payload still decodes.
	b, ok = decodeDataURI("data:text/plain;base64,aGk=")
	if !ok || string(b) != "hi" {
		t.Errorf("base64 decode: ok=%v got %q", ok, string(b))
	}
	// A malformed percent-escape can't be decoded: fall back to the raw payload.
	if b, ok := decodeDataURI("data:text/plain,%zz"); !ok || string(b) != "%zz" {
		t.Errorf("bad percent-escape fallback: ok=%v got %q", ok, string(b))
	}
	// No comma -> false.
	if _, ok := decodeDataURI("data:nope"); ok {
		t.Error("missing comma should fail")
	}
	// Bad base64 -> false.
	if _, ok := decodeDataURI("data:x;base64,@@@"); ok {
		t.Error("bad base64 should fail")
	}
}

// --- end-to-end: inline <svg> intrinsic-size layout -----------------------

// An SVG is laid out at its size and painted as nothing: the engine does not
// draw SVG. Each test below reads the size off where the next box lands.

func TestInlineSVGIntrinsicLayout(t *testing.T) {
	// An inline <svg> with no CSS size lays out at its viewBox's size.
	html := `<!doctype html><html><body style="margin:0;background:#fff">` +
		`<div style="display:flex">` +
		`<svg viewBox="0 0 40 40"><rect x="0" y="0" width="40" height="40" fill="#12ab34"/></svg>` +
		`<div style="width:10px;height:10px;background:#ff00ff"></div>` +
		`</div></body></html>`
	img := renderHTMLTest(t, html, 200, 100)
	assertPixel(t, img, 20, 20, 0xff, 0xff, 0xff, "the svg itself paints nothing")
	assertPixel(t, img, 45, 5, 0xff, 0x00, 0xff, "sibling starts where the 40px svg ends")
	assertPixel(t, img, 55, 5, 0xff, 0xff, 0xff, "and is 10px wide")
}

func TestFlexRowSVGSiblingNotOverlapped(t *testing.T) {
	// A flex item's preferredWidth (used to size a flex row before it has a
	// definite width) special-cased only the "img" tag, never "svg" — fine
	// as long as an inline SVG stayed CSS-display:inline (appendElementInline
	// always sizes it correctly regardless of display, via a separate tag
	// switch), but hasBlockLevelChild has no such exception: an SVG made
	// display:block (Tailwind's own preflight reset,
	// `img,svg,video,...{display:block}`) routed its ANCESTOR's preferredWidth
	// through the "widest block child" branch instead, which recurses into
	// preferredWidth for the SVG with no img/svg case of its own — falling
	// through to a generic inline-content measurement that sees only the
	// SVG's non-text <path>/<rect> children and reports ~0. Confirmed live on
	// tailwindcss.com: the nav logo (an <svg class="h-5">, sized by CSS alone,
	// no width/height attributes) measured as a zero-width flex item, so its
	// sibling (a version-badge button) rendered overlapping it at the row's
	// left edge instead of to its right (engine#129).
	html := `<!doctype html><html><body style="margin:0;background:#fff">` +
		`<style>svg{display:block}</style>` +
		`<div style="display:flex;align-items:center">` +
		`<svg viewBox="0 0 100 20" style="height:20px"><rect width="100" height="20" fill="#1e90ff"/></svg>` +
		`<div style="width:10px;height:10px;background:#ff00ff"></div>` +
		`</div>` +
		`</body></html>`
	img := renderHTMLTest(t, html, 200, 30)
	assertPixel(t, img, 50, 10, 0xff, 0xff, 0xff, "the svg itself paints nothing")
	assertPixel(t, img, 95, 5, 0xff, 0xff, 0xff, "svg sized by CSS alone, no width/height attrs: 100px wide")
	assertPixel(t, img, 105, 5, 0xff, 0x00, 0xff, "sibling positioned AFTER the svg, not overlapping it")
}

// --- end-to-end: <img src=svg> sized by width/height attrs ----------------

func TestImgSVGAttrSizing(t *testing.T) {
	// A 10x10-viewBox SVG requested at width/height 50 takes a 50x50 box.
	html := `<!doctype html><html><body style="margin:0;background:#fff">` +
		`<div style="display:flex">` +
		`<img width="50" height="50" src="data:image/svg+xml,` +
		`%3Csvg%20xmlns='http://www.w3.org/2000/svg'%20viewBox='0%200%2010%2010'%3E` +
		`%3Crect%20width='10'%20height='10'%20fill='%2300cc44'/%3E%3C/svg%3E">` +
		`<div style="width:10px;height:10px;background:#ff00ff"></div>` +
		`</div></body></html>`
	img := renderHTMLTest(t, html, 200, 120)
	assertPixel(t, img, 25, 25, 0xff, 0xff, 0xff, "the svg itself paints nothing")
	assertPixel(t, img, 55, 5, 0xff, 0x00, 0xff, "sibling starts where the 50px image ends")
}

// --- end-to-end: broken inline <svg> degrades to empty (no crash) ---------

func TestBrokenSVGRendersEmpty(t *testing.T) {
	// An <svg> with neither viewBox nor size has no intrinsic size: the page
	// still renders (white), never crashes.
	html := `<!doctype html><html><body style="margin:0;background:#fff">` +
		`<svg><rect fill="#ff0000"/></svg></body></html>`
	img := renderHTMLTest(t, html, 120, 80)
	assertPixel(t, img, 5, 5, 0xff, 0xff, 0xff, "broken svg leaves page white")
}

// renderHTMLTest renders an HTML string offline (JS disabled for determinism).
func renderHTMLTest(t *testing.T, html string, w, h int) *image.RGBA {
	t.Helper()
	e := New()
	e.DisableJS = true
	img, _, err := e.RenderHTML(context.Background(), html, "https://demo.test/", image.Rect(0, 0, w, h))
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	return img
}
