// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"testing"

	"github.com/go-webengine/engine/dom"
)

// A shadow root is the container of what its host shows: a script fills it,
// replaces what is in it and looks things up in it.
func TestShadowRootIsAContainer(t *testing.T) {
	root, logs, _ := runJS(t, page(`
		var host = document.getElementById('d');
		var shadow = host.attachShadow({mode: 'open'});
		console.log('kind=' + shadow.nodeType + ' ' + (shadow instanceof ShadowRoot) + ' ' + (shadow.host === host) + ' ' + shadow.isConnected);
		shadow.innerHTML = '<span id="one">one</span><b class="k">two</b>';
		console.log('html=' + shadow.innerHTML + ' n=' + shadow.childNodes.length + '/' + shadow.children.length);
		var one = shadow.getElementById('one');
		console.log('find=' + (shadow.querySelector('.k') === shadow.lastChild) + ' ' + shadow.querySelectorAll('*').length +
			' ' + (shadow.firstElementChild === one) + ' ' + (one.parentNode === shadow) + ' ' + one.isConnected +
			' ' + (document.getElementById('one') === null) + ' ' + shadow.contains(one));
		one.remove();
		console.log('removed=' + shadow.childNodes.length + ' ' + one.isConnected + ' ' + (one.parentNode === null));
		var i = document.createElement('i');
		i.textContent = 'only';
		shadow.replaceChildren(i, ' text');
		console.log('replaced=' + shadow.innerHTML + '|' + shadow.textContent);
		shadow.prepend(one);
		shadow.append(document.createElement('u'));
		shadow.insertBefore(document.createElement('em'), i);
		console.log('order=' + shadow.children.map(function (c) { return c.localName; }).join(','));
		shadow.removeChild(one);
		shadow.textContent = 'plain';
		console.log('text=' + shadow.innerHTML + ' ' + shadow.hasChildNodes());
		// A node that leaves the shadow tree for the document is in one place.
		var moved = document.createElement('s');
		shadow.appendChild(moved);
		document.body.appendChild(moved);
		console.log('moved=' + shadow.contains(moved) + ' ' + (moved.parentNode === document.body));
	`))
	mustHave(t, logs,
		"kind=11 true true true",
		`html=<span id="one">one</span><b class="k">two</b> n=2/2`,
		"find=true 2 true true true true true",
		"removed=1 false true",
		"replaced=<i>only</i> text|only text",
		"order=span,em,i,u",
		"text=plain true",
		"moved=false true",
	)
	host := dom.Find(root, "div")
	if host.Shadow == nil || len(host.Shadow.Children) != 1 || host.Shadow.Children[0].Text != "plain" {
		t.Fatalf("shadow tree = %+v, want the one text node", host.Shadow)
	}
	if s := dom.Find(root, "s"); s == nil || s.ShadowHost != nil {
		t.Errorf("the node moved to the document still names a shadow host: %+v", s)
	}
}
