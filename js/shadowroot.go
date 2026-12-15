// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"strings"

	"github.com/go-webengine/engine/internal/jsvm"

	"github.com/go-webengine/engine/dom"
)

// ShadowRoot (DOM Standard, "Interface ShadowRoot").
//
// A custom element that renders into a shadow tree treats its shadow root as
// the container of what it shows: it sets its innerHTML or textContent,
// replaces its children, and looks things up in it. GitHub's <relative-time>
// writes the date it shows with shadowRoot.replaceChildren(), and showed
// nothing while the shadow root here could only be appended to.
//
// The top-level nodes of a shadow tree have no parent in the dom package
// (see dom.ShadowRoot), so the root's members are written out here over its
// list of nodes instead of being an element's.

// wrapShadowRoot returns the JS object for a shadow root, the same one every
// time: el.shadowRoot read twice, or compared with what attachShadow()
// returned, is one object.
func (b *binder) wrapShadowRoot(sr *dom.ShadowRoot) jsvm.Value {
	if sr == nil {
		return jsvm.Null()
	}
	if o, ok := b.shadowCache[sr]; ok {
		return o
	}
	o := b.vm.NewObject()
	if b.shadowCache == nil {
		b.shadowCache = map[*dom.ShadowRoot]*jsvm.Object{}
	}
	b.shadowCache[sr] = o
	if p := b.protos["ShadowRoot"]; p != nil {
		_ = o.SetPrototype(p)
	}

	elements := func() []*dom.Node {
		var out []*dom.Node
		for _, c := range sr.Children {
			if c.Type == dom.Element {
				out = append(out, c)
			}
		}
		return out
	}
	// holder stands in for the root where a function of the tree wants a
	// node with children: it has the root's nodes, which do not have it as
	// their parent.
	holder := func() *dom.Node {
		return &dom.Node{Type: dom.Element, Tag: "#fragment", Children: sr.Children}
	}
	// insert puts the nodes args stand for before ref, or at the end.
	insert := func(args []jsvm.Value, ref *dom.Node) {
		for _, a := range args {
			child := b.coerceNode(a)
			if child == nil {
				continue
			}
			c := b.changing(child)
			sr.InsertBefore(child, ref)
			b.changed(c)
		}
	}
	// clear empties the root, with the callbacks that calls for.
	clear := func() {
		old := sr.Children
		sr.Clear()
		if b.isConnected(sr.Host) {
			for _, c := range old {
				b.disconnected(c)
			}
		}
	}

	b.accessor(o, "nodeType", func() jsvm.Value { return b.vm.ToValue(11) }, nil)
	b.accessor(o, "nodeName", func() jsvm.Value { return b.vm.ToValue("#document-fragment") }, nil)
	b.accessor(o, "host", func() jsvm.Value { return b.wrap(sr.Host) }, nil)
	// The mode is not recorded (see dom.ShadowRoot): every root is open.
	b.accessor(o, "mode", func() jsvm.Value { return b.vm.ToValue("open") }, nil)
	b.accessor(o, "isConnected", func() jsvm.Value { return b.vm.ToValue(b.isConnected(sr.Host)) }, nil)
	b.accessor(o, "ownerDocument", func() jsvm.Value { return b.documentValue() }, nil)
	b.accessor(o, "parentNode", func() jsvm.Value { return jsvm.Null() }, nil)
	b.accessor(o, "activeElement", func() jsvm.Value { return jsvm.Null() }, nil)
	sheets := jsvm.Value(b.vm.NewArray())
	b.accessor(o, "adoptedStyleSheets", func() jsvm.Value { return sheets }, func(v jsvm.Value) { sheets = v })

	b.accessor(o, "childNodes", func() jsvm.Value { return b.wrapList(sr.Children) }, nil)
	b.accessor(o, "children", func() jsvm.Value { return b.wrapList(elements()) }, nil)
	b.accessor(o, "childElementCount", func() jsvm.Value { return b.vm.ToValue(len(elements())) }, nil)
	b.accessor(o, "firstChild", func() jsvm.Value {
		if len(sr.Children) == 0 {
			return jsvm.Null()
		}
		return b.wrap(sr.Children[0])
	}, nil)
	b.accessor(o, "lastChild", func() jsvm.Value {
		if len(sr.Children) == 0 {
			return jsvm.Null()
		}
		return b.wrap(sr.Children[len(sr.Children)-1])
	}, nil)
	b.accessor(o, "firstElementChild", func() jsvm.Value {
		if els := elements(); len(els) > 0 {
			return b.wrap(els[0])
		}
		return jsvm.Null()
	}, nil)
	b.accessor(o, "lastElementChild", func() jsvm.Value {
		if els := elements(); len(els) > 0 {
			return b.wrap(els[len(els)-1])
		}
		return jsvm.Null()
	}, nil)

	b.accessor(o, "textContent",
		func() jsvm.Value { return b.vm.ToValue(dom.TextContent(holder())) },
		func(v jsvm.Value) {
			clear()
			if text := v.String(); text != "" {
				sr.AppendChild(dom.NewText(text))
			}
		})
	b.accessor(o, "innerHTML",
		func() jsvm.Value { return b.vm.ToValue(dom.InnerHTML(holder())) },
		func(v jsvm.Value) {
			nodes, err := dom.ParseFragment(v.String())
			if err != nil {
				b.logf("innerHTML: %v", err)
				return
			}
			clear()
			for _, n := range nodes {
				sr.AppendChild(n)
			}
			if b.isConnected(sr.Host) {
				for _, n := range nodes {
					b.connected(n)
				}
			}
		})

	o.Set("appendChild", func(call jsvm.FunctionCall) jsvm.Value {
		if b.node(call.Argument(0)) == nil {
			return jsvm.Null()
		}
		insert(call.Arguments[:1], nil)
		return call.Argument(0)
	})
	o.Set("append", func(call jsvm.FunctionCall) jsvm.Value {
		insert(call.Arguments, nil)
		return jsvm.Undefined()
	})
	o.Set("prepend", func(call jsvm.FunctionCall) jsvm.Value {
		var first *dom.Node
		if len(sr.Children) > 0 {
			first = sr.Children[0]
		}
		insert(call.Arguments, first)
		return jsvm.Undefined()
	})
	o.Set("insertBefore", func(call jsvm.FunctionCall) jsvm.Value {
		if b.node(call.Argument(0)) == nil {
			return jsvm.Null()
		}
		insert(call.Arguments[:1], b.node(call.Argument(1)))
		return call.Argument(0)
	})
	o.Set("removeChild", func(call jsvm.FunctionCall) jsvm.Value {
		child := b.node(call.Argument(0))
		if child == nil {
			return jsvm.Null()
		}
		c := b.changing(child)
		if sr.RemoveChild(child) {
			b.changed(c)
		}
		return call.Argument(0)
	})
	o.Set("replaceChildren", func(call jsvm.FunctionCall) jsvm.Value {
		clear()
		insert(call.Arguments, nil)
		return jsvm.Undefined()
	})
	o.Set("hasChildNodes", func(jsvm.FunctionCall) jsvm.Value { return b.vm.ToValue(len(sr.Children) > 0) })
	o.Set("contains", func(call jsvm.FunctionCall) jsvm.Value {
		n := b.node(call.Argument(0))
		for _, c := range sr.Children {
			if contains(c, n) {
				return b.vm.ToValue(true)
			}
		}
		return b.vm.ToValue(false)
	})
	o.Set("getRootNode", func(jsvm.FunctionCall) jsvm.Value { return o })

	o.Set("querySelector", func(call jsvm.FunctionCall) jsvm.Value {
		if got := b.query(holder(), call.Argument(0).String(), true); len(got) > 0 {
			return b.wrap(got[0])
		}
		return jsvm.Null()
	})
	o.Set("querySelectorAll", func(call jsvm.FunctionCall) jsvm.Value {
		return b.wrapList(b.query(holder(), call.Argument(0).String(), false))
	})
	o.Set("getElementById", func(call jsvm.FunctionCall) jsvm.Value {
		return b.wrap(byID(holder(), call.Argument(0).String()))
	})
	o.Set("getElementsByTagName", func(call jsvm.FunctionCall) jsvm.Value {
		return b.wrapList(byTag(holder(), strings.ToLower(call.Argument(0).String())))
	})

	// Events do not travel through a shadow root here: a listener on one is
	// kept by nobody and never called.
	noop := func(jsvm.FunctionCall) jsvm.Value { return jsvm.Undefined() }
	o.Set("addEventListener", noop)
	o.Set("removeEventListener", noop)
	o.Set("dispatchEvent", func(jsvm.FunctionCall) jsvm.Value { return b.vm.ToValue(true) })
	return o
}

// shadowRootOf returns the shadow root n is a top-level node of, or nil.
func shadowRootOf(n *dom.Node) *dom.ShadowRoot {
	if n == nil || n.Parent != nil || n.ShadowHost == nil || n.ShadowHost.Shadow == nil {
		return nil
	}
	for _, c := range n.ShadowHost.Shadow.Children {
		if c == n {
			return n.ShadowHost.Shadow
		}
	}
	return nil
}

// parentValue is n's parentNode: its parent, or the shadow root it is a
// top-level node of.
func (b *binder) parentValue(n *dom.Node) jsvm.Value {
	if sr := shadowRootOf(n); sr != nil {
		return b.wrapShadowRoot(sr)
	}
	return b.wrap(n.Parent)
}
