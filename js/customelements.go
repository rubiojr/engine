// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"errors"
	"fmt"
	"strings"

	"github.com/dop251/goja"

	"github.com/go-webengine/engine/dom"
)

// Custom elements (HTML Standard, "Custom elements").
//
// A page built of custom elements is inert until their classes run: the
// element in the markup is an empty tag, and what it shows is put there by
// its class's constructor and its connectedCallback. So the registry here
// does what a browser's does, and not only keeps the definitions:
//
//   - customElements.define() upgrades the elements of that name already in
//     the document, in tree order.
//   - An element of a defined name is constructed where it is made: by
//     document.createElement(), by new on its class, by cloneNode() and
//     importNode(). One a script made before the definition, or that came in
//     as markup (innerHTML, insertAdjacentHTML), is upgraded when it is put
//     in the document.
//   - connectedCallback and disconnectedCallback run as an element enters and
//     leaves the document, and attributeChangedCallback as an observed
//     attribute is set or removed, each before the call that caused it
//     returns: a script reads what the callback rendered on its next line.
//
// The callbacks of an upgrade come in the standard's order: the constructor,
// attributeChangedCallback for each observed attribute the element has, then
// connectedCallback when it is in the document.
//
// What is left out: customized built-in elements (define's extends option and
// the is attribute), form-associated elements, adoptedCallback (there is one
// document), and the class and style attributes as observed ones when they
// change through classList and style rather than setAttribute. A constructor
// that does not return the element it was given is not an error here. An
// exception in a constructor or a callback is logged and ends that one call
// only, as a browser reports it and carries on.
//
// One thing is particular to this engine. An element's object has the DOM's
// members as its own properties, where a browser has them on the interface
// prototypes, so a member of the same name on a custom element's class would
// never be reached. adoptClass moves those of the element's own properties
// out of the way and leaves them reachable from the class as super's.

// customElementDef is one definition in the registry.
type customElementDef struct {
	name      string
	ctor      *goja.Object
	construct func(newTarget *goja.Object, args ...goja.Value) (*goja.Object, error)
	proto     *goja.Object
	observed  map[string]bool

	connected, disconnected, attributeChanged goja.Callable
}

// ceConstruction is an entry of the construction stack: an element being
// upgraded, until its class's constructor reaches HTMLElement's, which gives
// the element out as the object under construction and leaves the entry
// without it.
type ceConstruction struct {
	def     *customElementDef
	wrapper *goja.Object
}

// ceWaiter is a promise customElements.whenDefined() gave out for a name that
// was not defined yet.
type ceWaiter struct {
	promise goja.Value
	resolve func(interface{}) error
}

// newCustomElementRegistry builds window.customElements.
func (b *binder) newCustomElementRegistry() *goja.Object {
	o := b.vm.NewObject()
	o.Set("define", func(call goja.FunctionCall) goja.Value {
		b.defineCustomElement(call.Argument(0).String(), call.Argument(1))
		return goja.Undefined()
	})
	o.Set("get", func(call goja.FunctionCall) goja.Value {
		if def := b.customElements[call.Argument(0).String()]; def != nil {
			return def.ctor
		}
		return goja.Undefined()
	})
	o.Set("getName", func(call goja.FunctionCall) goja.Value {
		if ctor, ok := call.Argument(0).(*goja.Object); ok {
			if def := b.definitionOf(ctor); def != nil {
				return b.vm.ToValue(def.name)
			}
		}
		return goja.Null()
	})
	o.Set("upgrade", func(call goja.FunctionCall) goja.Value {
		if root := b.node(call.Argument(0)); root != nil {
			b.upgradeTree(root)
		}
		return goja.Undefined()
	})
	o.Set("whenDefined", func(call goja.FunctionCall) goja.Value {
		name := call.Argument(0).String()
		if def := b.customElements[name]; def != nil {
			return b.resolved(def.ctor)
		}
		if w := b.ceWaiters[name]; w != nil {
			return w.promise
		}
		p, resolve, _ := b.vm.NewPromise()
		w := &ceWaiter{promise: b.vm.ToValue(p), resolve: resolve}
		if b.ceWaiters == nil {
			b.ceWaiters = map[string]*ceWaiter{}
		}
		b.ceWaiters[name] = w
		return w.promise
	})
	return o
}

// defineCustomElement is customElements.define(): it records the definition,
// upgrades the document's elements of that name and settles the promise
// whenDefined() gave out for it. It throws what the standard has define()
// throw for a name or a constructor that is taken, and for a constructor that
// is not one.
func (b *binder) defineCustomElement(name string, ctorVal goja.Value) {
	ctor, _ := ctorVal.(*goja.Object)
	construct, ok := goja.AssertConstructor(ctorVal)
	if ctor == nil || !ok {
		panic(b.vm.NewTypeError("Failed to execute 'define' on 'CustomElementRegistry': parameter 2 is not a constructor"))
	}
	if b.customElements[name] != nil {
		panic(b.domException("NotSupportedError", fmt.Sprintf("Failed to execute 'define' on 'CustomElementRegistry': the name %q has already been used with this registry", name)))
	}
	if b.definitionOf(ctor) != nil {
		panic(b.domException("NotSupportedError", "Failed to execute 'define' on 'CustomElementRegistry': this constructor has already been used with this registry"))
	}
	proto, _ := ctor.Get("prototype").(*goja.Object)
	if proto == nil {
		panic(b.vm.NewTypeError("Failed to execute 'define' on 'CustomElementRegistry': the constructor's prototype is not an object"))
	}
	def := &customElementDef{name: name, ctor: ctor, construct: construct, proto: proto}
	callback := func(name string) goja.Callable {
		fn, _ := goja.AssertFunction(proto.Get(name))
		return fn
	}
	def.connected = callback("connectedCallback")
	def.disconnected = callback("disconnectedCallback")
	def.attributeChanged = callback("attributeChangedCallback")
	if def.attributeChanged != nil {
		if list := ctor.Get("observedAttributes"); list != nil && !goja.IsUndefined(list) && !goja.IsNull(list) {
			def.observed = map[string]bool{}
			b.vm.ForOf(list, func(v goja.Value) bool {
				def.observed[v.String()] = true
				return true
			})
		}
	}
	if b.customElements == nil {
		b.customElements = map[string]*customElementDef{}
	}
	b.customElements[name] = def

	var matching []*dom.Node
	for _, n := range b.subtreeElements(b.root) {
		if n.Tag == name {
			matching = append(matching, n)
		}
	}
	for _, n := range matching {
		b.upgrade(n, def)
	}
	if w := b.ceWaiters[name]; w != nil {
		delete(b.ceWaiters, name)
		_ = w.resolve(ctor)
	}
}

// definitionOf returns the definition whose constructor is ctor, or nil.
func (b *binder) definitionOf(ctor *goja.Object) *customElementDef {
	if ctor == nil {
		return nil
	}
	for _, def := range b.customElements {
		if def.ctor == ctor {
			return def
		}
	}
	return nil
}

// constructElement is the body of HTMLElement's constructor, and of the other
// structural interfaces', which a custom element's class reaches with
// super(). It gives the class the element to build on: the element being
// upgraded, when the class is being constructed for an upgrade, and else a
// new element of the name the class is defined for, which is what new on the
// class makes. A constructor that is not a custom element's gets a plain
// object of its own prototype, as before there were custom elements here:
// nil tells goja to keep the object it allocated.
func (b *binder) constructElement(call goja.ConstructorCall) *goja.Object {
	def := b.definitionOf(call.NewTarget)
	if n := len(b.ceStack); n > 0 {
		top := &b.ceStack[n-1]
		// A class that was not constructed with new, so has no new.target,
		// can only be the one being upgraded.
		if top.wrapper != nil && (def == nil || def == top.def) {
			w := top.wrapper
			top.wrapper = nil
			return w
		}
	}
	if def == nil {
		return nil
	}
	n := dom.NewElement(def.name)
	w, ok := b.wrap(n).(*goja.Object)
	if !ok {
		return nil
	}
	b.adoptClass(w, def)
	b.markCustom(n, def)
	return w
}

// markCustom records that n is a custom element of def's class: its
// constructor has run, or is running under new.
func (b *binder) markCustom(n *dom.Node, def *customElementDef) {
	if b.ceCustom == nil {
		b.ceCustom = map[*dom.Node]*customElementDef{}
	}
	b.ceCustom[n] = def
}

// upgradeByName upgrades n if its name is a defined one.
func (b *binder) upgradeByName(n *dom.Node) {
	if n == nil || n.Type != dom.Element || len(b.customElements) == 0 {
		return
	}
	if def := b.customElements[n.Tag]; def != nil {
		b.upgrade(n, def)
	}
}

// upgradeTree upgrades the elements of defined names in root's subtree, root
// among them, in tree order.
func (b *binder) upgradeTree(root *dom.Node) {
	if root == nil || len(b.customElements) == 0 {
		return
	}
	for _, n := range b.subtreeElements(root) {
		b.upgradeByName(n)
	}
}

// upgrade makes n, an element that is not a custom one yet, an instance of
// def's class: it runs the class's constructor on it, then
// attributeChangedCallback for each observed attribute it has, then
// connectedCallback if it is in the document. An element whose constructor
// threw is left as it is and not tried again.
func (b *binder) upgrade(n *dom.Node, def *customElementDef) {
	if b.ceCustom[n] != nil || b.ceFailed[n] || b.expired() {
		return
	}
	wrapper, ok := b.wrap(n).(*goja.Object)
	if !ok {
		return
	}
	b.adoptClass(wrapper, def)
	b.ceStack = append(b.ceStack, ceConstruction{def: def, wrapper: wrapper})
	err := b.constructCustom(def)
	b.ceStack = b.ceStack[:len(b.ceStack)-1]
	if err != nil {
		if b.ceFailed == nil {
			b.ceFailed = map[*dom.Node]bool{}
		}
		b.ceFailed[n] = true
		if !b.passInterrupt(err) {
			b.logf("custom element %s: constructor: %s", def.name, describeError(err))
		}
		return
	}
	b.markCustom(n, def)
	if def.attributeChanged != nil {
		for _, name := range n.AttrNames() {
			if def.observed[name] {
				b.elementCallback(def, "attributeChangedCallback", def.attributeChanged, wrapper,
					b.vm.ToValue(name), goja.Null(), b.vm.ToValue(n.Attr[name]), goja.Null())
			}
		}
	}
	if b.isConnected(n) {
		b.elementCallback(def, "connectedCallback", def.connected, wrapper)
	}
}

// constructCustom runs def's constructor, turning a panic in it into an error.
func (b *binder) constructCustom(def *customElementDef) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = panicError(r)
		}
	}()
	_, err = def.construct(def.ctor)
	return err
}

// elementCallback calls one of a custom element's callbacks. What it throws
// is logged and goes no further.
func (b *binder) elementCallback(def *customElementDef, what string, fn goja.Callable, this goja.Value, args ...goja.Value) {
	if fn == nil || b.expired() {
		return
	}
	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				err = panicError(r)
			}
		}()
		_, err = fn(this, args...)
	}()
	if err != nil && !b.passInterrupt(err) {
		b.logf("custom element %s: %s: %s", def.name, what, describeError(err))
	}
}

// panicError is what a call into script panicked with, as an error.
func panicError(r interface{}) error {
	if err, ok := r.(error); ok {
		return err
	}
	return fmt.Errorf("panic: %v", r)
}

// passInterrupt reports whether err is the interrupt that stops a script: the
// budget is spent, or the caller gave up. goja clears an interrupt as it
// raises it, so one that ended a call made from inside a running script would
// stop that call alone, and the script around it would run on with nothing
// left to stop it. passInterrupt raises it again for that script.
func (b *binder) passInterrupt(err error) bool {
	var interrupted *goja.InterruptedError
	if !errors.As(err, &interrupted) {
		return false
	}
	b.vm.Interrupt(interrupted.Value())
	return true
}

// adoptClass makes wrapper, an element's object, an instance of def's class:
// the class's prototype becomes its prototype, and the element's own
// properties that the class, or a class it extends, has a member of the same
// name for are moved out of the way, so that the class's member is the one a
// script reaches. A moved property is still what super finds: it is kept
// with the element, and Element.prototype has an accessor of its name that
// goes to it.
func (b *binder) adoptClass(wrapper *goja.Object, def *customElementDef) {
	_ = wrapper.SetPrototype(def.proto)
	if b.ceUnshadow == nil {
		fn, err := b.vm.RunString(unshadowSource)
		if err != nil {
			b.logf("custom elements: %v", err)
			return
		}
		build, _ := goja.AssertFunction(fn)
		isBuiltin := func(call goja.FunctionCall) goja.Value {
			o, _ := call.Argument(0).(*goja.Object)
			for _, p := range b.protos {
				if p == o {
					return b.vm.ToValue(true)
				}
			}
			return b.vm.ToValue(false)
		}
		helper, err := build(goja.Undefined(), b.protos["Element"], b.vm.ToValue(isBuiltin))
		if err != nil {
			b.logf("custom elements: %v", err)
			return
		}
		b.ceUnshadow, _ = goja.AssertFunction(helper)
	}
	if b.ceUnshadow == nil {
		return
	}
	if _, err := b.ceUnshadow(goja.Undefined(), wrapper, def.proto); err != nil && !b.passInterrupt(err) {
		b.logf("custom element %s: %s", def.name, describeError(err))
	}
}

// unshadowSource is adoptClass's work, in script because it is all property
// descriptors. It evaluates to a function that takes Element.prototype and a
// test for the interface prototypes, and returns the function adoptClass
// calls with an element's object and its class's prototype.
const unshadowSource = `(function (elementProto, isBuiltin) {
	var stashKey = Symbol("built-in members");
	var known = new WeakMap();
	var own = Object.prototype.hasOwnProperty;
	function members(proto) {
		var names = known.get(proto);
		if (names) return names;
		names = [];
		for (var p = proto, depth = 0; p && depth < 64 && !isBuiltin(p); p = Object.getPrototypeOf(p), depth++) {
			var list = Object.getOwnPropertyNames(p);
			for (var i = 0; i < list.length; i++) {
				if (list[i] !== "constructor") names.push(list[i]);
			}
		}
		known.set(proto, names);
		return names;
	}
	function forward(name) {
		if (own.call(elementProto, name)) return;
		Object.defineProperty(elementProto, name, {
			configurable: true,
			enumerable: false,
			get: function () {
				var stash = this == null ? undefined : this[stashKey];
				var d = stash && stash[name];
				if (!d) return undefined;
				return d.get ? d.get.call(this) : d.value;
			},
			set: function (v) {
				var stash = this == null ? undefined : this[stashKey];
				var d = stash && stash[name];
				if (!d) {
					Object.defineProperty(this, name, {value: v, writable: true, enumerable: true, configurable: true});
				} else if (d.set) {
					d.set.call(this, v);
				} else if (!d.get) {
					d.value = v;
				}
			}
		});
	}
	return function (el, proto) {
		var names = members(proto);
		var stash = el[stashKey];
		for (var i = 0; i < names.length; i++) {
			var name = names[i];
			var d = Object.getOwnPropertyDescriptor(el, name);
			if (!d || !d.configurable) continue;
			if (!stash) {
				stash = Object.create(null);
				Object.defineProperty(el, stashKey, {value: stash});
			}
			if (!(name in stash)) stash[name] = d;
			delete el[name];
			forward(name);
		}
	};
})`

// isConnected reports whether n is in the document, a shadow tree of an
// element that is in the document counting as in it.
func (b *binder) isConnected(n *dom.Node) bool {
	for depth := 0; n != nil && depth <= 4*maxDOMWalkDepth; depth++ {
		if n == b.root {
			return true
		}
		if n.Parent != nil {
			n = n.Parent
			continue
		}
		// The top of a shadow tree has no parent, only its host.
		if shadowRootOf(n) == nil {
			return false
		}
		n = n.ShadowHost
	}
	return false
}

// subtreeElements returns the elements of root's subtree in tree order, root
// first if it is one, with each element's shadow tree before its children.
// The content of a <template> is not part of it. The walk stops at the depth
// every walk of the tree in this package stops at.
func (b *binder) subtreeElements(root *dom.Node) []*dom.Node {
	var out []*dom.Node
	var walk func(n *dom.Node, depth int)
	walk = func(n *dom.Node, depth int) {
		if n == nil || depth > maxDOMWalkDepth {
			return
		}
		if n.Type == dom.Element && !strings.HasPrefix(n.Tag, "#") {
			out = append(out, n)
		}
		if n.Shadow != nil {
			for _, c := range n.Shadow.Children {
				walk(c, depth+1)
			}
		}
		for _, c := range n.Children {
			walk(c, depth+1)
		}
	}
	walk(root, 0)
	return out
}

// treeChange is what a change to the tree is about to move: the nodes, and
// which of them are in the document now. See changing and changed.
type treeChange struct {
	nodes []*dom.Node
	was   []bool
}

// changing is called before nodes are inserted somewhere or taken out, and
// its result given to changed once they have been. A fragment stands for its
// children, which are what an insertion moves. With no custom element
// defined there is nothing to do for a change, and changing returns nil.
func (b *binder) changing(nodes ...*dom.Node) *treeChange {
	if len(b.customElements) == 0 {
		return nil
	}
	c := &treeChange{}
	add := func(n *dom.Node) {
		if n != nil && n.Type == dom.Element {
			c.nodes = append(c.nodes, n)
			c.was = append(c.was, b.isConnected(n))
		}
	}
	for _, n := range nodes {
		if n != nil && n.Tag == "#fragment" && n.Type == dom.Element {
			for _, gc := range n.Children {
				add(gc)
			}
			continue
		}
		add(n)
	}
	if len(c.nodes) == 0 {
		return nil
	}
	return c
}

// changed runs the callbacks a change to the tree calls for: for each moved
// node, disconnectedCallback down its subtree if it was in the document, and
// connectedCallback, or the upgrade that was waiting for it, if it is in the
// document now.
func (b *binder) changed(c *treeChange) {
	if c == nil {
		return
	}
	for i, n := range c.nodes {
		if c.was[i] {
			b.disconnected(n)
		}
		if b.isConnected(n) {
			b.connected(n)
		}
	}
}

// connected is called for a node that has just entered the document.
func (b *binder) connected(root *dom.Node) {
	if len(b.customElements) == 0 {
		return
	}
	for _, n := range b.subtreeElements(root) {
		if def := b.ceCustom[n]; def != nil {
			// A callback further up may have taken this one out again.
			if def.connected != nil && b.isConnected(n) {
				b.elementCallback(def, "connectedCallback", def.connected, b.wrap(n))
			}
			continue
		}
		b.upgradeByName(n)
	}
}

// disconnected is called for a node that has just left the document.
func (b *binder) disconnected(root *dom.Node) {
	if len(b.ceCustom) == 0 {
		return
	}
	for _, n := range b.subtreeElements(root) {
		if def := b.ceCustom[n]; def != nil && def.disconnected != nil {
			b.elementCallback(def, "disconnectedCallback", def.disconnected, b.wrap(n))
		}
	}
}

// attributeChanged is called once an attribute of n has been set or removed.
func (b *binder) attributeChanged(n *dom.Node, name, oldVal string, hadOld bool) {
	def := b.ceCustom[n]
	if def == nil || def.attributeChanged == nil || !def.observed[name] {
		return
	}
	old, cur := goja.Null(), goja.Null()
	if hadOld {
		old = b.vm.ToValue(oldVal)
	}
	if v, ok := n.Attribute(name); ok {
		cur = b.vm.ToValue(v)
	}
	b.elementCallback(def, "attributeChangedCallback", def.attributeChanged, b.wrap(n),
		b.vm.ToValue(name), old, cur, goja.Null())
}

// The tree changes a script makes, each with the callbacks it calls for.

func (b *binder) appendChild(parent, child *dom.Node) {
	if parent == nil || child == nil || parent == child {
		return
	}
	b.noteInsertedLink(child)
	c := b.changing(child)
	dom.AppendChild(parent, child)
	b.changed(c)
}

func (b *binder) insertBefore(parent, child, ref *dom.Node) {
	if parent == nil || child == nil || parent == child {
		return
	}
	b.noteInsertedLink(child)
	c := b.changing(child)
	dom.InsertBefore(parent, child, ref)
	b.changed(c)
}

func (b *binder) removeChild(parent, child *dom.Node) {
	if parent == nil || child == nil || child.Parent != parent {
		return
	}
	c := b.changing(child)
	dom.RemoveChild(parent, child)
	b.changed(c)
}

// replaceContent runs replace, which replaces all the children of n, or of
// its content if n is a <template>, with others.
func (b *binder) replaceContent(n *dom.Node, replace func()) {
	target := n
	if n.Tag == "template" && n.Content != nil {
		target = n.Content
	}
	if len(b.customElements) == 0 || !b.isConnected(target) {
		replace()
		return
	}
	old := append([]*dom.Node(nil), target.Children...)
	replace()
	for _, c := range old {
		if c.Parent != target {
			b.disconnected(c)
		}
	}
	for _, c := range append([]*dom.Node(nil), target.Children...) {
		b.connected(c)
	}
}

func (b *binder) setInnerHTML(n *dom.Node, htmlSrc string) (err error) {
	b.replaceContent(n, func() { err = dom.SetInnerHTML(n, htmlSrc) })
	return err
}

func (b *binder) setTextContent(n *dom.Node, text string) {
	b.replaceContent(n, func() { dom.SetTextContent(n, text) })
}
