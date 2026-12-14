// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import "testing"

func TestDocumentIsTheParentOfItsNodes(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		var root = document.documentElement;
		console.log('first=' + (document.firstElementChild === root) + ' ' + (document.lastElementChild === root) +
			' ' + document.childElementCount + ' ' + (document.children[0] === root) +
			' ' + (document.childNodes[document.childNodes.length - 1] === root) + ' ' + document.hasChildNodes());
		console.log('node=' + document.nodeName + ' ' + document.parentNode + ' ' + document.ownerDocument +
			' ' + document.isConnected + ' ' + (document.getRootNode() === document));
		console.log('view=' + (document.defaultView === window) + ' domain=' + document.domain);
	`))
	mustHave(t, logs,
		"first=true true 1 true true true",
		"node=#document null null true true",
		"view=true domain=ex.com",
	)
}

func TestElementAttributesList(t *testing.T) {
	_, logs, _ := runJS(t, `<html><body><p id="p" data-b="2" class="c" title="t"></p><script>
		var p = document.getElementById('p'), attrs = p.attributes;
		console.log('list=' + attrs.length + ' ' + [...attrs].map(function (a) { return a.name + '=' + a.value; }).join(','));
		console.log('named=' + attrs.getNamedItem('CLASS').value + ' ' + attrs.getNamedItem('nope') + ' ' +
			attrs.item(0).name + ' ' + attrs.item(9) + ' ' + attrs['data-b'].value + ' ' + (attrs[0].ownerElement === p));
		var names = [];
		for (var i = 0; i < attrs.length; i++) names.push(attrs[i].nodeName);
		for (var key in attrs) names.push('key:' + key);
		console.log('walk=' + names.join(','));
		attrs.getNamedItem('title').value = 'changed';
		console.log('set=' + p.getAttribute('title') + ' ' + attrs.getNamedItem('title').value);
		console.log('none=' + document.createElement('i').attributes.length);
	</script></body></html>`)
	mustHave(t, logs,
		"list=4 id=p,data-b=2,class=c,title=t",
		"named=c null id null 2 true",
		"walk=id,data-b,class,title,key:0,key:1,key:2,key:3",
		"set=changed changed",
		"none=0",
	)
}

func TestURLSearchParamsIterates(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		var seen = [];
		for (var [key, value] of new URLSearchParams("a=1&b=two&a=3")) seen.push(key + ":" + value);
		console.log('pairs=' + seen.join(','));
		console.log('spread=' + [...new URLSearchParams({x: 'y'})].join('|') + ' ' + Array.from(new URLSearchParams('')).length);
		console.log('object=' + JSON.stringify(Object.fromEntries(new URLSearchParams('k=v&n=1'))));
	`))
	mustHave(t, logs, "pairs=a:1,b:two,a:3", "spread=x,y 0", `object={"k":"v","n":"1"}`)
}
