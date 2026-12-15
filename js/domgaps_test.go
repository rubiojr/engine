// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"slices"
	"testing"
)

// wantLogs fails unless the page's script logged every line of want.
func wantLogs(t *testing.T, script string, want ...string) {
	t.Helper()
	_, logs, _ := runJS(t, page(script))
	for _, w := range want {
		if !slices.Contains(logs, "log: "+w) {
			t.Errorf("missing %q in logs %q", w, logs)
		}
	}
}

func TestBtoaAndAtobAreLatin1(t *testing.T) {
	wantLogs(t, `
		console.log('b=' + btoa('éÿ'));
		var s = atob('6f8=');
		console.log('a=' + s.length + ':' + s.charCodeAt(0) + ':' + s.charCodeAt(1));
		try { btoa('Ā'); console.log('no throw'); } catch (e) { console.log('threw'); }
	`, "b=6f8=", "a=2:233:255", "threw")
}

func TestCSSEscape(t *testing.T) {
	for in, want := range map[string]string{
		"a.b":      `a\.b`,
		"1a":       `\31 a`,
		"-1":       `-\31 `,
		"-":        `\-`,
		"a b":      `a\ b`,
		"é_-x":     "é_-x",
		"\x00":     "�",
		"\x1f":     `\1f `,
		"plain-id": "plain-id",
	} {
		if got := cssEscapeIdent(in); got != want {
			t.Errorf("cssEscapeIdent(%q) = %q, want %q", in, got, want)
		}
	}
	wantLogs(t, `console.log(CSS.escape('a:b') + ' ' + CSS.supports('display', 'grid'))`, `a\:b false`)
}

func TestNodeFilterAndElementInterfaces(t *testing.T) {
	wantLogs(t, `
		console.log('nf=' + NodeFilter.SHOW_ELEMENT + ',' + NodeFilter.SHOW_TEXT + ',' + NodeFilter.SHOW_COMMENT + ',' + NodeFilter.FILTER_ACCEPT);
		var d = document.createElement('dialog');
		console.log('dialog=' + (d instanceof HTMLDialogElement) + ',' + (d instanceof HTMLElement));
		console.log('types=' + typeof HTMLDetailsElement + ',' + typeof HTMLSlotElement);
		d.scrollTo(0, 0); d.scroll(0, 0); d.scrollBy(0, 0);
		console.log('scrolled');
	`, "nf=1,4,128,1", "dialog=true,true", "types=function,function", "scrolled")
}

func TestElementSiblingsOfTextAndComment(t *testing.T) {
	wantLogs(t, `
		var d = document.createElement('div');
		d.innerHTML = '<i></i>text<!--c--><b></b>';
		var text = d.childNodes[1], comment = d.childNodes[2];
		console.log('text=' + text.previousElementSibling.tagName + ',' + text.nextElementSibling.tagName);
		console.log('comment=' + comment.previousElementSibling.tagName + ',' + comment.nextElementSibling.tagName);
	`, "text=I,B", "comment=I,B")
}

// A TreeWalker shows a comment for SHOW_COMMENT only, not for SHOW_TEXT,
// and walks a shadow tree from its root, as a template library that looks
// for its markers does.
func TestTreeWalkerOverCommentsAndShadowTree(t *testing.T) {
	wantLogs(t, `
		var d = document.createElement('div');
		d.innerHTML = 'a<!--m--><p>b</p>';
		function walk(root, show) {
			var w = document.createTreeWalker(root, show), out = [], n;
			while ((n = w.nextNode())) out.push(n.nodeType);
			return out.join('');
		}
		console.log('text=' + walk(d, NodeFilter.SHOW_TEXT));
		console.log('comment=' + walk(d, NodeFilter.SHOW_COMMENT));

		var host = document.createElement('div');
		var sr = host.attachShadow({mode: 'open'});
		sr.innerHTML = '<span>x<!--one--></span><!--two--><em></em>';
		console.log('shadow=' + walk(sr, NodeFilter.SHOW_COMMENT | NodeFilter.SHOW_ELEMENT));
		var w = document.createTreeWalker(sr, NodeFilter.SHOW_COMMENT);
		console.log('root=' + (w.root === sr) + ',' + (w.currentNode === sr));
		var first = w.nextNode();
		console.log('first=' + first.data + ',' + (w.currentNode === first));
		w.currentNode = sr;
		console.log('again=' + w.nextNode().data);
		console.log('sibling=' + sr.firstChild.nextSibling.data + ',' + sr.lastChild.previousSibling.data);
	`, "text=33", "comment=8", "shadow=1881", "root=true,true", "first=one,true", "again=one", "sibling=two,two")
}
