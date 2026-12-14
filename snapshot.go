// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package engine

import (
	"github.com/go-webengine/engine/css"
	"github.com/go-webengine/engine/dom"
)

// Style returns n's computed style as of the document's last settled
// layout: what a page script's getComputedStyle(n) reads from. ok is false
// for a node the cascade did not style (a text node, or one that is no
// longer in the document), and after Close.
//
// It is for a host that reads the settled page rather than paints it, such
// as one that saves the page and must tell which elements are displayed.
// The style is the engine's own and must not be changed.
func (d *LiveDocument) Style(n *dom.Node) (*css.Style, bool) {
	if d.closed || d.rp == nil {
		return nil, false
	}
	st, ok := d.rp.sm[n]
	return st, ok && st != nil
}

// Media is the media the document is styled for: its viewport width, the
// device scale and the preferred colour scheme. A host evaluates a media
// query against it with css.MediaAppliesTo to learn whether the engine
// applied a sheet.
func (d *LiveDocument) Media() css.Media {
	return d.e.media(d.vpW)
}

// ContentHeight is the height of the document's laid-out content in CSS
// pixels, as of its last settled layout: what Frame reports as
// RenderInfo.ContentHeight, without painting anything. It is 0 after Close.
func (d *LiveDocument) ContentHeight() float64 {
	if d.closed || d.rp == nil {
		return 0
	}
	return d.rp.height
}
