// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package officecanvas

import (
	"image"
	"testing"

	"github.com/go-webengine/engine/css"
	"github.com/go-webengine/engine/paint"
)

// Groups: one member stays as it is, none is nothing, an EndGroup with no
// group is ignored, and a page-covering rectangle inside a group is a shape,
// not the slide's background.
func TestGroupEdges(t *testing.T) {
	c := New(image.Rect(0, 0, 100, 100), nil, nil)
	c.EndGroup()
	c.BeginGroup()
	c.EndGroup()
	if len(c.Page().Shapes) != 0 {
		t.Error("an empty group left a shape")
	}
	var full paint.Path
	full.RoundRect(paint.Rect{W: 100, H: 100}, 0)
	c.BeginGroup()
	c.Fill(&full, css.Color{R: 9, A: 255}, false)
	c.EndGroup()
	if p := c.Page(); p.Background != nil || len(p.Shapes) != 1 || p.Shapes[0].Kind != KindFill {
		t.Errorf("one member: %+v", p)
	}
	if s := c.VectorSupport(); s.Clips || s.RadialGradients {
		t.Errorf("support %+v", s)
	}
}
