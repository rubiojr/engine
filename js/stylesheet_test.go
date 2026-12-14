// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"reflect"
	"strings"
	"testing"

	"github.com/go-webengine/engine/dom"
)

func TestConstructedStyleSheetKeepsItsRules(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		var sheet = new CSSStyleSheet();
		console.log('is=' + (sheet instanceof CSSStyleSheet) + ' empty=' + sheet.cssRules.length);
		console.log('at=' + sheet.insertRule('.a { color: red }') + ',' + sheet.insertRule('@media print { .b { color: blue } }', 1) + ',' + sheet.insertRule('.c{}', 1));
		console.log('rules=' + sheet.cssRules.map(function (r) { return r.type + ':' + (r.selectorText || r.cssText.slice(0, 6)); }).join('|'));
		sheet.deleteRule(0);
		console.log('left=' + sheet.cssRules.length + ' first=' + sheet.cssRules[0].cssText);
		function thrown(fn) { try { fn(); return 'none'; } catch (e) { return e.name; } }
		console.log('bad=' + thrown(function () { sheet.insertRule('not a rule'); }) +
			',' + thrown(function () { sheet.insertRule('.x{}', 9); }) +
			',' + thrown(function () { sheet.deleteRule(9); }) +
			',' + thrown(function () { sheet.insertRule('.open {'); }));
		sheet.replaceSync('/* one */ .p{} .q{}');
		console.log('replaced=' + sheet.cssRules.length + ':' + sheet.cssRules[0].selectorText);
		document.adoptedStyleSheets = [sheet];
		console.log('adopted=' + (document.adoptedStyleSheets[0] === sheet));
		sheet.replace('.z{}').then(function (s) { console.log('async=' + (s === sheet) + ':' + s.cssRules.length); });
	`))
	mustHave(t, logs,
		"is=true empty=0",
		"at=0,1,1",
		"rules=1:.a|1:.c|4:@media",
		"left=2 first=.c{}",
		"bad=SyntaxError,IndexSizeError,IndexSizeError,SyntaxError",
		"replaced=2:.p",
		"adopted=true",
		"async=true:1",
	)
}

// A rule put in through a <style> element's sheet is in the element's text,
// which is what the cascade and a serialized document read.
func TestStyleElementSheetWritesItsText(t *testing.T) {
	root, logs, _ := runJS(t, `<html><head><style id="s">.a{color:red}
.b{color:blue}</style></head><body><p id="p"></p><script>
		var el = document.getElementById('s'), sheet = el.sheet;
		console.log('same=' + (sheet === el.sheet) + ' owner=' + (sheet.ownerNode === el) + ' n=' + sheet.cssRules.length);
		console.log('all=' + document.styleSheets.length + ':' + (document.styleSheets[0] === sheet));
		sheet.insertRule('.c{color:green}', sheet.cssRules.length);
		sheet.insertRule('.first{}', 0);
		sheet.deleteRule(1);
		console.log('none=' + document.getElementById('p').sheet);
		var made = document.createElement('style');
		document.head.appendChild(made);
		made.sheet.insertRule('.made{margin:0}');
	</script></body></html>`)
	mustHave(t, logs, "same=true owner=true n=2", "all=1:true", "none=undefined")
	if got, want := dom.TextContent(dom.Find(root, "style")), ".first{}\n.b{color:blue}\n.c{color:green}"; got != want {
		t.Errorf("style text = %q, want %q", got, want)
	}
	var made *dom.Node
	for _, n := range byTag(root, "style") {
		made = n
	}
	if got := dom.TextContent(made); got != ".made{margin:0}" {
		t.Errorf("made style text = %q", got)
	}
}

func TestSplitCSSRules(t *testing.T) {
	cases := []struct {
		src  string
		want []string
	}{
		{"", nil},
		{" /* only a comment */ ", nil},
		{".a{color:red}.b{color:blue}", []string{".a{color:red}", ".b{color:blue}"}},
		{"/* c */ .a { x: y } /* d */", []string{".a { x: y }"}},
		{`@import url("a;b.css"); .a{}`, []string{`@import url("a;b.css");`, ".a{}"}},
		{"@media (min-width: 1px) { .a{} .b{} } .c{}", []string{"@media (min-width: 1px) { .a{} .b{} }", ".c{}"}},
		{`.a::before{content:"}"} .b{}`, []string{`.a::before{content:"}"}`, ".b{}"}},
		{`.a{background:url(x\}y)} .b{}`, []string{`.a{background:url(x\}y)}`, ".b{}"}},
		{".a{color:red", []string{".a{color:red"}},
	}
	for _, c := range cases {
		if got := splitCSSRules(c.src); !reflect.DeepEqual(got, c.want) {
			t.Errorf("splitCSSRules(%q) = %q, want %q", c.src, got, c.want)
		}
	}
	for rule, want := range map[string]bool{
		".a{}": true, "@font-face{font-family:x}": true, "@import 'a.css';": true,
		"": false, "plain": false, ".a{": false, "{}": false, ".a{} .b{}": false, "@ {}": false,
	} {
		if got := validCSSRule(strings.TrimSpace(rule)); got != want {
			t.Errorf("validCSSRule(%q) = %v, want %v", rule, got, want)
		}
	}
}
