// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package dom

import "testing"

func shadowTags(nodes []*Node) string {
	out := ""
	for _, n := range nodes {
		out += n.Tag + " "
	}
	return out
}

func TestShadowRootInsertRemoveClear(t *testing.T) {
	host := NewElement("x-host")
	sr := &ShadowRoot{Host: host}
	host.Shadow = sr
	a, b, c := NewElement("a"), NewElement("b"), NewElement("c")
	inner := NewElement("i")
	AppendChild(a, inner)

	sr.AppendChild(a)
	sr.InsertBefore(b, a)
	sr.InsertBefore(c, nil)
	if got := shadowTags(sr.Children); got != "b a c " {
		t.Fatalf("children = %q, want %q", got, "b a c ")
	}
	if inner.ShadowHost != host || a.Parent != nil {
		t.Errorf("a node in the shadow tree: host %v, parent %v", inner.ShadowHost, a.Parent)
	}

	// Inserting a node that is already there moves it.
	sr.InsertBefore(c, b)
	if got := shadowTags(sr.Children); got != "c b a " {
		t.Errorf("children after a move = %q, want %q", got, "c b a ")
	}

	frag := NewElement("#fragment")
	AppendChild(frag, NewElement("f1"))
	AppendChild(frag, NewElement("f2"))
	sr.InsertBefore(frag, a)
	if got := shadowTags(sr.Children); got != "c b f1 f2 a " {
		t.Errorf("children after a fragment = %q, want %q", got, "c b f1 f2 a ")
	}

	if !sr.RemoveChild(a) || sr.RemoveChild(a) {
		t.Error("RemoveChild should report the one removal")
	}
	if inner.ShadowHost != nil {
		t.Error("a removed subtree still names the host")
	}

	// A node appended elsewhere leaves the shadow root, and a node appended
	// under one that is in a shadow tree joins it.
	light := NewElement("div")
	AppendChild(light, b)
	if got := shadowTags(sr.Children); got != "c f1 f2 " || b.ShadowHost != nil || b.Parent != light {
		t.Errorf("after moving b out: children %q, host %v", got, b.ShadowHost)
	}
	late := NewElement("late")
	AppendChild(late, NewElement("deep"))
	InsertBefore(c, late, nil)
	if late.ShadowHost != host || late.Children[0].ShadowHost != host {
		t.Error("a node inserted under a shadow tree's node does not name the host")
	}

	sr.Clear()
	if len(sr.Children) != 0 || c.ShadowHost != nil || late.ShadowHost != nil {
		t.Errorf("after Clear: %d children, host %v", len(sr.Children), c.ShadowHost)
	}
}
