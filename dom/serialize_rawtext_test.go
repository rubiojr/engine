// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package dom

import (
	"strings"
	"testing"
)

// TestSerializeRawTextElements pins the HTML Standard's fragment
// serialization of raw text: the text of <style>, <script> and their like is
// written as it is, while ordinary text and attribute values are escaped the
// way a browser's innerHTML escapes them.
func TestSerializeRawTextElements(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"style child combinator and quotes",
			`<style>ul > li{color:red} a[href*="x"]::after{content:"&"}</style>`,
			`<style>ul > li{color:red} a[href*="x"]::after{content:"&"}</style>`},
		{"script comparison",
			`<script>if (a < b && c > d) x = "y";</script>`,
			`<script>if (a < b && c > d) x = "y";</script>`},
		{"text is escaped, quotes are not",
			`<p>a &lt; b &amp; "c" 'd'</p>`,
			`<p>a &lt; b &amp; "c" 'd'</p>`},
		{"attribute value",
			`<a title="x &quot;y&quot; &lt;z&gt; &amp; 'w'">t</a>`,
			`<a title="x &quot;y&quot; &lt;z&gt; &amp; 'w'">t</a>`},
		{"non-breaking space",
			"<p title=\"a b\">c d</p>",
			`<p title="a&nbsp;b">c&nbsp;d</p>`},
		{"svg style is not raw text",
			`<svg><style>a &gt; b{fill:red}</style></svg>`,
			`<svg><style>a &gt; b{fill:red}</style></svg>`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			nodes, err := ParseFragment(c.src)
			if err != nil {
				t.Fatal(err)
			}
			var sb strings.Builder
			for _, n := range nodes {
				sb.WriteString(OuterHTML(n))
			}
			if got := sb.String(); got != c.want {
				t.Errorf("OuterHTML:\n got %s\nwant %s", got, c.want)
			}
		})
	}
}

// TestSerializeStyleRoundTrip pins what the escaping broke: a stylesheet read
// back from its serialization is the stylesheet that went in.
func TestSerializeStyleRoundTrip(t *testing.T) {
	const css = `ul > li + li{content:"<&>"}`
	style := NewElement("style")
	AppendChild(style, NewText(css))
	nodes, err := ParseFragment(OuterHTML(style))
	if err != nil || len(nodes) != 1 {
		t.Fatalf("ParseFragment: %v, %d nodes", err, len(nodes))
	}
	if got := TextContent(nodes[0]); got != css {
		t.Errorf("round trip: got %q, want %q", got, css)
	}
}

// TestInsertBeforeItself pins the DOM Standard's pre-insert step 3: a node
// inserted before itself stays where it is. It went to the end of its parent,
// so body.prepend(body.firstChild) moved the first child last.
func TestInsertBeforeItself(t *testing.T) {
	order := func(p *Node) string {
		var tags []string
		for _, c := range p.Children {
			tags = append(tags, c.Tag)
		}
		return strings.Join(tags, ",")
	}
	build := func() (*Node, []*Node) {
		p := NewElement("div")
		kids := []*Node{NewElement("a"), NewElement("b"), NewElement("c")}
		for _, k := range kids {
			AppendChild(p, k)
		}
		return p, kids
	}
	for i, want := range []string{"a,b,c", "a,b,c", "a,b,c"} {
		p, kids := build()
		InsertBefore(p, kids[i], kids[i])
		if got := order(p); got != want {
			t.Errorf("InsertBefore(child %d, itself) = %s, want %s", i, got, want)
		}
		if kids[i].Parent != p {
			t.Errorf("child %d lost its parent", i)
		}
	}
}
