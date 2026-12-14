// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package engine

import (
	"context"
	"image"
	"testing"

	"github.com/go-webengine/engine/css"
	"github.com/go-webengine/engine/dom"
)

// TestLiveDocumentStyle pins the computed style a host reads from a settled
// document: a script-hidden element is display:none, its sibling is not, and
// a closed document answers nothing.
func TestLiveDocumentStyle(t *testing.T) {
	const src = `<!doctype html><html><body><p id="a">a</p><p id="b">b</p>
<script>document.getElementById("b").style.display = "none";</script></body></html>`
	root, err := dom.Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	e := New()
	e.PreferredColorScheme = "light"
	ld, err := e.OpenDocument(context.Background(), &Document{URL: "https://example.invalid/", Root: root, HTML: src}, image.Rect(0, 0, 800, 600))
	if err != nil {
		t.Fatal(err)
	}
	a, _ := ld.QuerySelector("#a")
	b, _ := ld.QuerySelector("#b")
	if st, ok := ld.Style(a); !ok || st.Display == css.DisplayNone {
		t.Errorf("#a: ok=%v style=%+v, want a displayed element", ok, st)
	}
	if st, ok := ld.Style(b); !ok || st.Display != css.DisplayNone {
		t.Errorf("#b: ok=%v, want display:none", ok)
	}
	if _, ok := ld.Style(dom.NewText("x")); ok {
		t.Error("a node outside the document has a style")
	}
	if m := ld.Media(); m.Width != 800 || m.ColorScheme != "light" {
		t.Errorf("Media() = %+v, want width 800, light", m)
	}
	if !css.MediaAppliesTo("(max-width: 900px)", ld.Media()) || css.MediaAppliesTo("print", ld.Media()) {
		t.Error("MediaAppliesTo disagrees with the document's media")
	}
	ld.Close()
	if _, ok := ld.Style(a); ok {
		t.Error("a closed document still answers Style")
	}
}

// TestLiveDocumentMeasures pins what a host that measures the settled page
// reads: the height of its content, the box of a video (a replaced element
// that keeps the 300x150 of one with no frame loaded, or the size its
// attributes or CSS give it, whatever fallback content it holds), and that
// a popover nothing opened is not displayed.
func TestLiveDocumentMeasures(t *testing.T) {
	const src = `<!doctype html><html><head><style>body { margin: 0 } .sized { width: 120px; height: 90px }</style></head><body>
<div><video id="plain" src="a.mp4">fallback text that is not shown</video></div>
<div><video id="attrs" src="a.mp4" width="64" height="48"></video></div>
<div><a href="#"><video id="css" class="sized" src="a.mp4"></video></a></div>
<div id="pop" popover>popover</div>
<div style="height: 2000px"></div></body></html>`
	root, err := dom.Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	ld, err := New().OpenDocument(context.Background(), &Document{URL: "https://example.invalid/", Root: root, HTML: src}, image.Rect(0, 0, 800, 600))
	if err != nil {
		t.Fatal(err)
	}
	defer ld.Close()
	if h := ld.ContentHeight(); h < 2000 || h > 2600 {
		t.Errorf("ContentHeight() = %v, want the 2000px block and the videos above it", h)
	}
	rects := ld.Elements()
	for id, want := range map[string][2]float64{"plain": {300, 150}, "attrs": {64, 48}, "css": {120, 90}} {
		n, _ := ld.QuerySelector("#" + id)
		if r := rects[n]; r.W != want[0] || r.H != want[1] {
			t.Errorf("video #%s is %vx%v, want %vx%v", id, r.W, r.H, want[0], want[1])
		}
	}
	pop, _ := ld.QuerySelector("#pop")
	if st, ok := ld.Style(pop); !ok || st.Display != css.DisplayNone {
		t.Errorf("a popover nothing opened is displayed")
	}
}
