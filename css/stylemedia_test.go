// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package css

import (
	"strings"
	"testing"

	"github.com/go-webengine/engine/dom"
)

// TestStyleElementMediaAttribute pins HTML Standard §4.2.6: a <style>
// element's media attribute says which media its rules apply to. It was
// ignored, so a <style media="print"> and a
// <style media="(prefers-color-scheme: dark)"> both applied on a light
// screen — which is every linked sheet of a page saved as one file.
func TestStyleElementMediaAttribute(t *testing.T) {
	doc := func(second string) *dom.Node {
		root, err := dom.Parse(`<!doctype html><html><head><style>body{color:#008000}</style>` + second + `</head><body>x</body></html>`)
		if err != nil {
			t.Fatal(err)
		}
		return root
	}
	body := func(root *dom.Node) *dom.Node {
		var found *dom.Node
		var walk func(*dom.Node)
		walk = func(n *dom.Node) {
			if n.Tag == "body" {
				found = n
			}
			for _, c := range n.Children {
				walk(c)
			}
		}
		walk(root)
		return found
	}
	green, red := Color{R: 0, G: 128, B: 0, A: 255}, Color{R: 255, G: 0, B: 0, A: 255}
	screen := Media{Width: 1024, ColorScheme: "light"}
	cases := []struct {
		name, style string
		m           Media
		want        Color
	}{
		{"print sheet on screen", `<style media="print">body{color:#f00}</style>`, screen, green},
		{"print sheet in print", `<style media="print">body{color:#f00}</style>`, Media{Type: Print, Width: 1024}, red},
		{"dark sheet on a light screen", `<style media="(prefers-color-scheme: dark)">body{color:#f00}</style>`, screen, green},
		{"dark sheet on a dark screen", `<style media="(prefers-color-scheme: dark)">body{color:#f00}</style>`, Media{Width: 1024, ColorScheme: "dark"}, red},
		{"narrow sheet on a wide screen", `<style media="(max-width: 600px)">body{color:#f00}</style>`, screen, green},
		{"media all", `<style media="all">body{color:#f00}</style>`, screen, red},
		{"empty media", `<style media="">body{color:#f00}</style>`, screen, red},
		{"no media", `<style>body{color:#f00}</style>`, screen, red},
		{"screen sheet on screen", `<style media="screen">body{color:#f00}</style>`, screen, red},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := doc(c.style)
			sm := CascadeMedia(root, c.m, nil)
			if got := sm[body(root)].Color; got != c.want {
				t.Errorf("body colour = %v, want %v", got, c.want)
			}
		})
	}
}

// TestInlineStyleTextMedia pins the two readers of a document's embedded
// sheet: InlineStyleText gives every <style>, InlineStyleTextMedia only the
// ones whose media applies.
func TestInlineStyleTextMedia(t *testing.T) {
	root, err := dom.Parse(`<style>a{}</style><style media="print">b{}</style>`)
	if err != nil {
		t.Fatal(err)
	}
	if all := InlineStyleText(root); !strings.Contains(all, "a{}") || !strings.Contains(all, "b{}") {
		t.Errorf("InlineStyleText = %q, want both sheets", all)
	}
	if on := InlineStyleTextMedia(root, Media{Width: 1024}); !strings.Contains(on, "a{}") || strings.Contains(on, "b{}") {
		t.Errorf("InlineStyleTextMedia(screen) = %q, want the first sheet only", on)
	}
}
