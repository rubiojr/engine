// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package engine

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"image"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/net/html/charset"

	"github.com/go-webengine/engine/css"
	"github.com/go-webengine/engine/dom"
)

// maxSVGDim bounds an SVG's used pixel dimensions on each axis: an absurd
// CSS or viewBox size cannot ask for a layout box of any size.
const maxSVGDim = 4096

// maxSVGBlankPixels bounds the bitmap that stands for an SVG drawing
// (svgBlank), whatever size the drawing is laid out at.
const maxSVGBlankPixels = 250_000

// svgSize reports the used pixel size of an SVG document: its intrinsic size
// (svgIntrinsic), then the element's CSS width/height and the viewport width,
// as for a raster image, each axis held to maxSVGDim. It reports false when
// the document is not well-formed XML, is not an SVG, or has no usable
// intrinsic size, so that a broken SVG is laid out as an image that did not
// load.
func (e *Engine) svgSize(data []byte, st *css.Style, attrW, attrH, viewportW int) (w, h int, ok bool) {
	iw, ih, ok := svgIntrinsic(data)
	if !ok {
		return 0, 0, false
	}
	w, h = e.usedSize(st, attrW, attrH, iw, ih, viewportW)
	return min(w, maxSVGDim), min(h, maxSVGDim), true
}

// svgIntrinsic reads an SVG document's intrinsic size from its root element.
// The root's own width and height, in px, are that size, as in a browser; the
// viewBox is only the coordinate system, and stands in for a size the root
// does not give, the missing axis keeping the viewBox's ratio. A document with
// neither both lengths nor a viewBox has no intrinsic size.
//
// The whole document is read, not just its root, so that one a browser would
// refuse to draw (a syntax error anywhere in it) has no size either.
func svgIntrinsic(data []byte) (iw, ih int, ok bool) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.CharsetReader = charset.NewReaderLabel
	var ownW, ownH, vbW, vbH float64
	root := false
	for {
		t, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, 0, false
		}
		se, start := t.(xml.StartElement)
		if !start || root {
			continue
		}
		root = true
		if se.Name.Local != "svg" {
			return 0, 0, false
		}
		for _, a := range se.Attr {
			if a.Name.Space != "" {
				continue
			}
			switch a.Name.Local {
			case "width":
				ownW = svgPx(a.Value)
			case "height":
				ownH = svgPx(a.Value)
			case "viewBox":
				vbW, vbH = svgViewBox(a.Value)
			}
		}
	}
	if vbW <= 0 || vbH <= 0 {
		vbW, vbH = ownW, ownH
	}
	if !root || vbW <= 0 || vbH <= 0 {
		return 0, 0, false
	}
	switch {
	case ownW > 0 && ownH > 0:
		return iround(ownW), iround(ownH), true
	case ownW > 0:
		return iround(ownW), iround(ownW * vbH / vbW), true
	case ownH > 0:
		return iround(ownH * vbW / vbH), iround(ownH), true
	default:
		return iround(vbW), iround(vbH), true
	}
}

// svgPx reads a root width or height given in px, with or without the unit.
// Any other form (a percentage, em, a physical unit) is no fixed size, and is
// 0, as is a length that is not positive.
func svgPx(v string) float64 {
	v = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "px"))
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f <= 0 || math.IsInf(f, 0) || math.IsNaN(f) {
		return 0
	}
	return f
}

// svgViewBox reads the width and height of a viewBox: its third and fourth
// numbers, separated by spaces or commas. A viewBox that is not four finite
// numbers is 0, 0.
func svgViewBox(v string) (w, h float64) {
	fs := strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r' })
	if len(fs) != 4 {
		return 0, 0
	}
	var n [4]float64
	for i, f := range fs {
		x, err := strconv.ParseFloat(f, 64)
		if err != nil || math.IsInf(x, 0) || math.IsNaN(x) {
			return 0, 0
		}
		n[i] = x
	}
	return n[2], n[3]
}

// svgBlank is the bitmap that stands for an SVG drawing of w by h pixels. The
// engine does not draw SVG: the drawing has a size, which is what layout
// needs, and no pixels, so it paints as nothing. The bitmap holds at most
// maxSVGBlankPixels, with the drawing's ratio; paint stretches it to the size
// laid out, as it does any image decoded at another size than its box.
func svgBlank(w, h int) image.Image {
	if area := w * h; area > maxSVGBlankPixels {
		scale := math.Sqrt(float64(maxSVGBlankPixels) / float64(area))
		w = max(1, iround(float64(w)*scale))
		h = max(1, iround(float64(h)*scale))
	}
	return image.NewRGBA(image.Rect(0, 0, w, h))
}

// svgStandIn makes the bitmap an SVG's box is given: svgBlank. It is a
// variable so that a test can put a bitmap it can see in its place, and read
// where an SVG was laid out off the painted page.
var svgStandIn = svgBlank

// looksLikeSVG reports whether the fetched image bytes are an SVG document,
// judged by the src extension (".svg", ignoring any query/fragment) or by
// sniffing an "<svg" tag near the start of the content (covers http responses
// and data: URIs whose payload is SVG regardless of the declared media type).
func looksLikeSVG(data []byte, src string) bool {
	if srcLooksLikeSVG(src) {
		return true
	}
	head := data
	if len(head) > 1024 {
		head = head[:1024]
	}
	return bytes.Contains(bytes.ToLower(head), []byte("<svg"))
}

// srcLooksLikeSVG reports whether a src/url alone (no fetched bytes) identifies
// an SVG: a ".svg" path (ignoring any query/fragment) or an "image/svg" media
// type in a data: URI. It lets the image budgeter classify vector vs raster
// BEFORE fetching, so a wall of decorative SVGs never spends the raster budget.
func srcLooksLikeSVG(src string) bool {
	s := strings.ToLower(strings.TrimSpace(src))
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	return strings.HasSuffix(s, ".svg") || strings.Contains(s, "image/svg")
}

// usedSize resolves an SVG's used pixel size. Precedence, high to low: a
// definite CSS width/height (from the style), the HTML presentation width/height
// attributes (attrW/attrH, 0 == unset), then the intrinsic viewBox size (iw×ih).
// For each source a single specified axis derives the other from the intrinsic
// aspect ratio. Finally an image wider than the viewport is scaled down
// proportionally.
func (e *Engine) usedSize(st *css.Style, attrW, attrH, iw, ih, viewportW int) (int, int) {
	// The SVG's own size and the presentation attributes are CSS px; the
	// style and viewportW are in device px at a device scale (see
	// Engine.DeviceScale), so bring the former to device px too.
	if s := e.devScale(); s != 1 {
		sc := func(v int) int {
			if v <= 0 {
				return v
			}
			return iround(float64(v) * s)
		}
		iw, ih, attrW, attrH = sc(iw), sc(ih), sc(attrW), sc(attrH)
	}
	w, h := iw, ih
	// Presentation attributes (lower priority than CSS, applied first).
	switch {
	case attrW > 0 && attrH > 0:
		w, h = attrW, attrH
	case attrW > 0:
		w, h = attrW, iround(float64(attrW)*float64(ih)/float64(iw))
	case attrH > 0:
		w, h = iround(float64(attrH)*float64(iw)/float64(ih)), attrH
	}
	// CSS width/height overrides the presentation attributes.
	if cw, ch, ok := cssImageSize(st, iw, ih); ok {
		w, h = cw, ch
	}
	if viewportW > 0 && w > viewportW {
		nh := int(float64(h) * float64(viewportW) / float64(w))
		if nh < 1 {
			nh = 1
		}
		w, h = viewportW, nh
	}
	return w, h
}

// attrDim parses an HTML presentation dimension attribute (e.g. <img width>,
// <svg height>) as a non-negative pixel count, tolerating a trailing "px" or
// other unit suffix and ignoring percentages (which need a containing block).
// It returns 0 when absent, a percentage, or unparseable.
func attrDim(n *dom.Node, name string) int {
	v, ok := n.Attribute(name)
	if !ok {
		return 0
	}
	v = strings.TrimSpace(v)
	if strings.HasSuffix(v, "%") {
		return 0
	}
	end := 0
	for end < len(v) && (v[end] >= '0' && v[end] <= '9' || v[end] == '.') {
		end++
	}
	if end == 0 {
		return 0
	}
	f, err := strconv.ParseFloat(v[:end], 64)
	if err != nil || f <= 0 {
		return 0
	}
	return iround(f)
}

// svgTagCase and svgAttrCase restore the mixed-case SVG names that the HTML
// parser and our DOM lowercase. Only viewBox, the gradient elements and their
// layout attributes, and a few common SVG containers are restored; every
// other name is emitted lowercase, which is how SVG defines it. Values are
// never touched.
var svgTagCase = map[string]string{
	"lineargradient": "linearGradient",
	"radialgradient": "radialGradient",
	"clippath":       "clipPath",
	"textpath":       "textPath",
	"foreignobject":  "foreignObject",
}

var svgAttrCase = map[string]string{
	"viewbox":             "viewBox",
	"gradienttransform":   "gradientTransform",
	"gradientunits":       "gradientUnits",
	"spreadmethod":        "spreadMethod",
	"patterntransform":    "patternTransform",
	"patternunits":        "patternUnits",
	"preserveaspectratio": "preserveAspectRatio",
	"clippathunits":       "clipPathUnits",
	"startoffset":         "startOffset",
}

// serializeSVG serialises an inline <svg> DOM subtree back to SVG text, for
// svgSize and for LoadedImage.Data. It restores the handful of mixed-case names the DOM lowercased,
// sorts attributes for deterministic output, XML-escapes values and text, and
// ensures the root carries an xmlns. Elements are always written with an
// explicit end tag (valid XML for empties too).
//
// sm supplies each element's cascaded style so a `fill`/`stroke` resolved by
// an ordinary CSS rule (e.g. Tailwind's `fill-*`/`stroke-*` utility classes) is
// written into the regenerated XML as a `fill`/`stroke` attribute — whoever
// draws the text reads raw SVG presentation attributes and has no notion of
// this engine's CSS cascade, so without this override a class-driven paint
// colour is lost and every such path/shape is drawn with SVG's initial fill
// (black). sm may be nil (e.g. a synthetic/detached subtree with no
// computed styles), in which case every element's own original attributes
// pass through unchanged, exactly as before this override existed.
func serializeSVG(n *dom.Node, sm css.StyleMap) string {
	var sb strings.Builder
	writeSVGNode(&sb, n, true, sm)
	return sb.String()
}

func writeSVGNode(sb *strings.Builder, n *dom.Node, root bool, sm css.StyleMap) {
	switch n.Type {
	case dom.Text:
		xmlEscapeText(sb, n.Text)
		return
	case dom.Element:
		// handled below
	default:
		return
	}
	tag := n.Tag
	if c, ok := svgTagCase[tag]; ok {
		tag = c
	}
	sb.WriteByte('<')
	sb.WriteString(tag)
	attrs := n.Attr
	if st := sm[n]; st != nil {
		if st.FillSet || st.FillNone || st.StrokeSet || st.StrokeNone {
			attrs = make(map[string]string, len(n.Attr)+2)
			for k, v := range n.Attr {
				attrs[k] = v
			}
			switch {
			case st.FillNone:
				attrs["fill"] = "none"
			case st.FillSet:
				attrs["fill"] = fmt.Sprintf("#%02x%02x%02x", st.Fill.R, st.Fill.G, st.Fill.B)
			}
			switch {
			case st.StrokeNone:
				attrs["stroke"] = "none"
			case st.StrokeSet:
				attrs["stroke"] = fmt.Sprintf("#%02x%02x%02x", st.Stroke.R, st.Stroke.G, st.Stroke.B)
			}
		}
	}
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	hasXMLNS := false
	for _, k := range keys {
		name := k
		if c, ok := svgAttrCase[k]; ok {
			name = c
		}
		if k == "xmlns" {
			hasXMLNS = true
		}
		sb.WriteByte(' ')
		sb.WriteString(name)
		sb.WriteString(`="`)
		xmlEscapeAttr(sb, attrs[k])
		sb.WriteByte('"')
	}
	if root && !hasXMLNS {
		sb.WriteString(` xmlns="http://www.w3.org/2000/svg"`)
	}
	sb.WriteByte('>')
	for _, c := range n.Children {
		writeSVGNode(sb, c, false, sm)
	}
	sb.WriteString("</")
	sb.WriteString(tag)
	sb.WriteByte('>')
}

func xmlEscapeAttr(sb *strings.Builder, s string) {
	for _, r := range s {
		switch r {
		case '&':
			sb.WriteString("&amp;")
		case '<':
			sb.WriteString("&lt;")
		case '>':
			sb.WriteString("&gt;")
		case '"':
			sb.WriteString("&quot;")
		default:
			sb.WriteRune(r)
		}
	}
}

func xmlEscapeText(sb *strings.Builder, s string) {
	for _, r := range s {
		switch r {
		case '&':
			sb.WriteString("&amp;")
		case '<':
			sb.WriteString("&lt;")
		case '>':
			sb.WriteString("&gt;")
		default:
			sb.WriteRune(r)
		}
	}
}
