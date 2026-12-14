// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"strings"
	"testing"
	"time"

	"github.com/go-webengine/engine/dom"
)

// TestCustomElementUpgradeAttachesShadowFromTemplate is the confirmed real
// trigger (round 183, engine#319): developer.apple.com's own vendor bundle
// defines a custom element, AFTER the matching tag is already parsed into
// the static HTML, whose constructor calls attachShadow() and clones a
// <template>'s content into it. Before this round neither attachShadow()
// nor a real customElements.define() existed, so the shadow tree this
// pattern depends on was never built at all.
func TestCustomElementUpgradeAttachesShadowFromTemplate(t *testing.T) {
	html := `<html><head></head><body>
		<template id="tpl"><span class="greeting">hello</span></template>
		<my-widget></my-widget>
		<script>
			class MyWidget extends HTMLElement {
				constructor() {
					super();
					var tpl = document.getElementById('tpl');
					var shadow = this.attachShadow({mode: 'open'});
					shadow.appendChild(tpl.content.cloneNode(true));
				}
			}
			customElements.define('my-widget', MyWidget);
			var host = document.querySelector('my-widget');
			console.log('hasShadow=' + (host.shadowRoot !== null));
			console.log('hostIsRealElement=' + (host.tagName === 'MY-WIDGET'));
		</script>
	</body></html>`
	root, logs, _ := runJS(t, html)
	mustHave(t, logs, "hasShadow=true", "hostIsRealElement=true")

	host := dom.Find(root, "my-widget")
	if host == nil {
		t.Fatal("no <my-widget> element in the parsed tree")
	}
	if host.Shadow == nil {
		t.Fatal("attachShadow() did not attach a dom.ShadowRoot to the real element")
	}
	if host.Shadow.Host != host {
		t.Errorf("ShadowRoot.Host = %p, want %p (the host itself)", host.Shadow.Host, host)
	}
	if len(host.Shadow.Children) != 1 {
		t.Fatalf("expected exactly one cloned child in the shadow tree, got %d", len(host.Shadow.Children))
	}
	span := host.Shadow.Children[0]
	if span.Tag != "span" || dom.TextContent(span) != "hello" {
		t.Errorf("cloned shadow content = tag %q text %q, want span %q", span.Tag, dom.TextContent(span), "hello")
	}
	if span.Parent != nil {
		t.Errorf("a shadow tree's own top-level node must have a nil Parent (see ShadowRoot's doc comment), got %v", span.Parent)
	}
	if span.ShadowHost != host {
		t.Errorf("cloned shadow content's ShadowHost = %p, want %p", span.ShadowHost, host)
	}
}

// TestCustomElementNotUpgradedWithoutMatchingTag covers that define() for a
// tag with no matching element in the document is a safe no-op (the
// existing TestCustomElementsRegistry's own 'x-foo' case, generalised): no
// panic, no phantom construction.
func TestCustomElementNotUpgradedWithoutMatchingTag(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		function Ctor() { console.log('constructed'); }
		Ctor.prototype = Object.create(HTMLElement.prototype);
		customElements.define('never-present', Ctor);
	`))
	if has(logs, "constructed") {
		t.Error("constructor ran for a tag with no matching element")
	}
}

// TestCustomElementUpgradeConstructorThrowDoesNotAbortScript covers that a
// throwing constructor is contained (upgradeElement's own recover/err
// handling), matching every other best-effort callback path in this
// package — one bad custom element must not lose the rest of the script.
func TestCustomElementUpgradeConstructorThrowDoesNotAbortScript(t *testing.T) {
	html := `<html><body>
		<bad-widget></bad-widget>
		<script>
			class BadWidget extends HTMLElement {
				constructor() { super(); throw new Error('boom'); }
			}
			customElements.define('bad-widget', BadWidget);
			console.log('after-define');
		</script>
	</body></html>`
	_, logs, _ := runJS(t, html)
	mustHave(t, logs, "after-define")
}

// TestAttachShadowIsIdempotent covers calling attachShadow() twice on the
// same host (not a confirmed real trigger, but a cheap, obviously-correct
// guard against a double call silently orphaning the first shadow tree) —
// returns the SAME ShadowRoot rather than throwing or replacing it.
func TestAttachShadowIsIdempotent(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		var el = document.getElementById('d');
		var s1 = el.attachShadow({mode: 'open'});
		var s2 = el.attachShadow({mode: 'open'});
		console.log('same=' + (s1 === s2));
		console.log('hostSame=' + (s1.host === el));
	`))
	mustHave(t, logs, "same=true", "hostSame=true")
}

// logged returns the console.log lines that start with prefix, without it,
// joined with spaces: the order things happened in.
func logged(logs []string, prefix string) string {
	var out []string
	for _, l := range logs {
		if i := strings.Index(l, prefix); i >= 0 {
			out = append(out, l[i+len(prefix):])
		}
	}
	return strings.Join(out, " ")
}

// lifecycleClass is a custom element class that logs each of its callbacks.
const lifecycleClass = `
	class XItem extends HTMLElement {
		static get observedAttributes() { return ['kind']; }
		constructor() { super(); console.log('ce:ctor:' + this.id); }
		connectedCallback() { console.log('ce:connected:' + this.id); }
		disconnectedCallback() { console.log('ce:disconnected:' + this.id); }
		attributeChangedCallback(name, was, now) { console.log('ce:attr:' + name + ':' + was + ':' + now); }
		greet() { return 'hello from ' + this.id; }
	}
`

func TestCustomElementUpgradeRunsCallbacksInOrder(t *testing.T) {
	_, logs, _ := runJS(t, `<html><body>
		<x-item id="a" kind="one" other="x"></x-item>
		<script>`+lifecycleClass+`
			customElements.define('x-item', XItem);
			var el = document.getElementById('a');
			console.log('ce:is:' + (el instanceof XItem) + ':' + el.greet());
			el.setAttribute('kind', 'two');
			el.setAttribute('other', 'y');
			el.removeAttribute('kind');
			el.remove();
		</script>
	</body></html>`)
	got := logged(logs, "ce:")
	want := "ctor:a attr:kind:null:one connected:a is:true:hello from a attr:kind:one:two attr:kind:two:null disconnected:a"
	if got != want {
		t.Errorf("callbacks:\n got %s\nwant %s", got, want)
	}
}

func TestCustomElementIsConstructedByCreateElement(t *testing.T) {
	_, logs, _ := runJS(t, page(lifecycleClass+`
		customElements.define('x-item', XItem);
		var el = document.createElement('x-item');
		console.log('ce:made:' + (el instanceof XItem) + ':' + (el instanceof HTMLElement) + ':' + el.tagName);
		el.id = 'b';
		console.log('ce:greet:' + el.greet());
		document.body.appendChild(el);
		document.body.appendChild(el);
	`))
	got := logged(logs, "ce:")
	want := "ctor: made:true:true:X-ITEM greet:hello from b connected:b disconnected:b connected:b"
	if got != want {
		t.Errorf("callbacks:\n got %s\nwant %s", got, want)
	}
}

func TestCustomElementIsConstructedByNew(t *testing.T) {
	root, logs, _ := runJS(t, page(lifecycleClass+`
		customElements.define('x-item', XItem);
		var el = new XItem();
		el.id = 'n';
		console.log('ce:new:' + el.tagName + ':' + el.isConnected);
		document.body.append(el);
		console.log('ce:in:' + (document.querySelector('x-item') === el));
	`))
	got := logged(logs, "ce:")
	want := "ctor: new:X-ITEM:false connected:n in:true"
	if got != want {
		t.Errorf("callbacks:\n got %s\nwant %s", got, want)
	}
	if dom.Find(root, "x-item") == nil {
		t.Error("the element made with new is not in the document")
	}
}

// An element made before its name was defined, or that came in as markup, is
// upgraded when it enters the document.
func TestCustomElementIsUpgradedWhenInserted(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		var early = document.createElement('x-item');
		early.id = 'early';
		`+lifecycleClass+`
		customElements.define('x-item', XItem);
		console.log('ce:defined');
		var box = document.createElement('div');
		box.innerHTML = '<x-item id="m1"></x-item><p><x-item id="m2" kind="k"></x-item></p>';
		console.log('ce:detached:' + (box.firstChild instanceof XItem));
		document.body.appendChild(early);
		document.body.appendChild(box);
		box.innerHTML = '<x-item id="m3"></x-item>';
		document.getElementById('d').insertAdjacentHTML('beforeend', '<x-item id="m4"></x-item>');
	`))
	got := logged(logs, "ce:")
	want := "defined detached:false ctor:early connected:early " +
		"ctor:m1 connected:m1 ctor:m2 attr:kind:null:k connected:m2 " +
		"disconnected:m1 disconnected:m2 ctor:m3 connected:m3 ctor:m4 connected:m4"
	if got != want {
		t.Errorf("callbacks:\n got %s\nwant %s", got, want)
	}
}

func TestCustomElementCallbacksReachTheSubtree(t *testing.T) {
	_, logs, _ := runJS(t, page(lifecycleClass+`
		customElements.define('x-item', XItem);
		var box = document.createElement('section');
		for (var i = 1; i <= 2; i++) {
			var el = document.createElement('x-item');
			el.id = 's' + i;
			box.appendChild(el);
		}
		console.log('ce:built');
		document.body.appendChild(box);
		document.body.removeChild(box);
		var frag = document.createDocumentFragment();
		frag.appendChild(box);
		document.body.appendChild(frag);
	`))
	got := logged(logs, "ce:")
	want := "ctor: ctor: built connected:s1 connected:s2 disconnected:s1 disconnected:s2 connected:s1 connected:s2"
	if got != want {
		t.Errorf("callbacks:\n got %s\nwant %s", got, want)
	}
}

// A member of the class stands before the element's built-in one of the same
// name, which the class still reaches as super's.
func TestCustomElementClassMembersComeFirst(t *testing.T) {
	root, logs, _ := runJS(t, `<html><body>
		<x-over id="o" title="plain"></x-over>
		<script>
			class Base extends HTMLElement {
				get title() { return 'class title'; }
			}
			class XOver extends Base {
				get hidden() { return 'never'; }
				setAttribute(name, value) { super.setAttribute(name, value + '!'); }
				focus() { return 'class focus'; }
				get id() { return super.id + '?'; }
			}
			customElements.define('x-over', XOver);
			var el = document.querySelector('x-over');
			el.setAttribute('data-x', 'v');
			console.log('m:' + el.title + '|' + el.hidden + '|' + el.focus() + '|' + el.id + '|' + el.getAttribute('data-x'));
			var div = document.createElement('div');
			div.title = 'still';
			div.setAttribute('data-x', 'v');
			console.log('d:' + div.title + '|' + div.hidden + '|' + div.getAttribute('data-x'));
		</script>
	</body></html>`)
	mustHave(t, logs, "m:class title|never|class focus|o?|v!", "d:still|false|v")
	if got := dom.Find(root, "x-over").Attr["data-x"]; got != "v!" {
		t.Errorf("data-x = %q, want %q: super.setAttribute did not reach the element", got, "v!")
	}
}

func TestCustomElementWhenDefinedWaitsForTheDefinition(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		var p = customElements.whenDefined('x-late');
		console.log('same=' + (p === customElements.whenDefined('x-late')));
		p.then(function (ctor) { console.log('late=' + (ctor === Late)); });
		console.log('get=' + customElements.get('x-late') + ' name=' + customElements.getName(function () {}));
		setTimeout(function () { console.log('before-define'); customElements.define('x-late', Late); }, 0);
		class Late extends HTMLElement {}
		setTimeout(function () {
			customElements.whenDefined('x-late').then(function (ctor) {
				console.log('after=' + (ctor === Late) + ' name=' + customElements.getName(Late));
			});
		}, 1);
	`))
	mustHave(t, logs, "same=true", "get=undefined name=null", "late=true", "after=true name=x-late")
	var order []string
	for _, l := range logs {
		if strings.Contains(l, "before-define") || strings.Contains(l, "late=") {
			order = append(order, l)
		}
	}
	if len(order) != 2 || !strings.Contains(order[0], "before-define") {
		t.Errorf("whenDefined settled before the definition: %v", order)
	}
}

func TestCustomElementDefineRefusesWhatIsTaken(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		class A extends HTMLElement {}
		class B extends HTMLElement {}
		customElements.define('x-a', A);
		function attempt(label, fn) {
			try { fn(); console.log(label + '=ok'); } catch (e) { console.log(label + '=' + e.name); }
		}
		attempt('name', function () { customElements.define('x-a', B); });
		attempt('ctor', function () { customElements.define('x-b', A); });
		attempt('notctor', function () { customElements.define('x-c', {}); });
		attempt('fine', function () { customElements.define('x-b', B); });
	`))
	mustHave(t, logs, "name=NotSupportedError", "ctor=NotSupportedError", "notctor=TypeError", "fine=ok")
}

func TestCustomElementCopiesAreUpgraded(t *testing.T) {
	_, logs, _ := runJS(t, `<html><body>
		<template id="tpl"><x-item id="t"></x-item></template>
		<x-item id="orig" kind="k"></x-item>
		<script>`+lifecycleClass+`
			customElements.define('x-item', XItem);
			console.log('ce:--');
			var copy = document.getElementById('orig').cloneNode(true);
			console.log('ce:copy:' + (copy instanceof XItem));
			var tpl = document.getElementById('tpl');
			var inert = tpl.content.cloneNode(true);
			console.log('ce:inert:' + (inert.firstChild instanceof XItem));
			document.body.appendChild(inert);
			var live = document.importNode(tpl.content, true);
			console.log('ce:live:' + (live.firstChild instanceof XItem));
		</script>
	</body></html>`)
	got := logged(logs, "ce:")
	want := "ctor:orig attr:kind:null:k connected:orig -- ctor:orig attr:kind:null:k copy:true " +
		"inert:false ctor:t connected:t ctor:t live:true"
	if got != want {
		t.Errorf("callbacks:\n got %s\nwant %s", got, want)
	}
}

func TestCustomElementUpgradeCallUpgradesASubtree(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		var box = document.createElement('div');
		box.innerHTML = '<x-item id="u"></x-item>';
		`+lifecycleClass+`
		customElements.define('x-item', XItem);
		customElements.upgrade(box);
		console.log('ce:up:' + (box.firstChild instanceof XItem));
	`))
	if got, want := logged(logs, "ce:"), "ctor:u up:true"; got != want {
		t.Errorf("callbacks:\n got %s\nwant %s", got, want)
	}
}

// What a callback throws ends that call only.
func TestCustomElementCallbackErrorIsContained(t *testing.T) {
	_, logs, _ := runJS(t, `<html><body>
		<x-bad></x-bad><x-bad></x-bad>
		<script>
			var n = 0;
			class XBad extends HTMLElement {
				connectedCallback() { n++; throw new Error('boom'); }
			}
			customElements.define('x-bad', XBad);
			console.log('after=' + n);
		</script>
	</body></html>`)
	mustHave(t, logs, "after=2", "custom element x-bad: connectedCallback: Error: boom")
}

// A constructor that never ends is stopped by the budget, and so is the
// script that defined it: the interrupt is not used up by the constructor.
func TestCustomElementConstructorIsUnderTheBudget(t *testing.T) {
	root, err := dom.Parse(`<html><body><x-spin></x-spin><script>
		class XSpin extends HTMLElement { constructor() { super(); while (true) {} } }
		try { customElements.define('x-spin', XSpin); } catch (e) {}
		for (;;) {}
	</script></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan Result, 1)
	go func() { done <- Run(root, Options{PageURL: testURL, Timeout: 50 * time.Millisecond}) }()
	select {
	case res := <-done:
		if res.ScriptsFailed != 1 {
			t.Errorf("the script should have been stopped: %+v", res)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the script ran on past its budget")
	}
}

func TestCustomElementInShadowTreeIsConnected(t *testing.T) {
	_, logs, _ := runJS(t, page(lifecycleClass+`
		customElements.define('x-item', XItem);
		var host = document.getElementById('d');
		var inner = document.createElement('x-item');
		inner.id = 'sh';
		host.attachShadow({mode: 'open'}).appendChild(inner);
		console.log('ce:connected=' + inner.isConnected);
	`))
	if got, want := logged(logs, "ce:"), "ctor: connected:sh connected=true"; got != want {
		t.Errorf("callbacks:\n got %s\nwant %s", got, want)
	}
}
