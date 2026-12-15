// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"strings"

	"github.com/go-webengine/engine/internal/jsvm"

	"github.com/go-webengine/engine/dom"
)

// The CSSOM a script writes style rules through: CSSStyleSheet, the sheet of a
// <style> element and adoptedStyleSheets.
//
// A script reaches for these for two reasons. A CSS-in-JS library puts its
// rules in with style.sheet.insertRule() rather than as text, so a page it
// styles has no styles at all without it. And a script may only want to know
// whether a rule is one the browser takes: GitHub's loader of custom elements
// tries each of its selectors on a sheet it made for that, and stopped at the
// first one when insertRule() did not exist.
//
// The sheet of a <style> element reads and writes the element's text, which
// is what the cascade and a serialized document read, so a rule put in
// through the sheet styles the page and is kept with it. A sheet made with
// new CSSStyleSheet() keeps its own rules. Such a sheet styles nothing here,
// even when a document adopts it: adoptedStyleSheets keeps what it is given
// and no more.
//
// A rule is its text. cssRules is a list of objects that have the text and,
// for a style rule, the selector: enough to count the rules and to read them
// back, not the object model of declarations a browser has.

// styleSheet is the state of one CSSStyleSheet object.
type styleSheet struct {
	// owner is the <style> element whose text the sheet reads and writes; nil
	// for a constructed sheet.
	owner *dom.Node
	// rules are the sheet's rules: for a constructed sheet all there is, and
	// for a <style> element's the ones found in text.
	rules []string
	// text is the owner's text rules were split from. A script may write the
	// element's text behind the sheet's back, so the rules are only trusted
	// while the text is this one.
	text string
	read bool
}

// list returns the sheet's rules, splitting the owner's text again when it
// is not the text they came from.
func (s *styleSheet) list() []string {
	if s.owner == nil {
		return s.rules
	}
	if cur := dom.TextContent(s.owner); !s.read || cur != s.text {
		s.rules, s.text, s.read = splitCSSRules(cur), cur, true
	}
	return s.rules
}

// store makes rules the sheet's rules, writing them to the owner's text.
func (s *styleSheet) store(rules []string) {
	s.rules = rules
	if s.owner == nil {
		return
	}
	s.text, s.read = strings.Join(rules, "\n"), true
	dom.SetTextContent(s.owner, s.text)
}

// styleSheetFor returns the sheet of a <style> element, the same object every
// time it is asked for, and null for any other element.
func (b *binder) styleSheetFor(n *dom.Node) jsvm.Value {
	if n == nil || n.Tag != "style" {
		return jsvm.Null()
	}
	if o, ok := b.sheetCache[n]; ok {
		return o
	}
	o := b.vm.NewObject()
	if p := b.protos["CSSStyleSheet"]; p != nil {
		_ = o.SetPrototype(p)
	}
	b.defineStyleSheet(o, &styleSheet{owner: n})
	if b.sheetCache == nil {
		b.sheetCache = map[*dom.Node]*jsvm.Object{}
	}
	b.sheetCache[n] = o
	return o
}

// defineStyleSheet gives o the members of a CSSStyleSheet over s.
func (b *binder) defineStyleSheet(o *jsvm.Object, s *styleSheet) {
	rules := func() jsvm.Value {
		list := s.list()
		out := make([]interface{}, len(list))
		for i, text := range list {
			out[i] = b.newCSSRule(o, text)
		}
		return b.vm.NewArray(out...)
	}
	b.accessor(o, "cssRules", rules, nil)
	b.accessor(o, "rules", rules, nil)
	b.accessor(o, "ownerNode", func() jsvm.Value { return b.wrap(s.owner) }, nil)
	o.Set("ownerRule", jsvm.Null())
	o.Set("parentStyleSheet", jsvm.Null())
	o.Set("href", jsvm.Null())
	o.Set("title", jsvm.Null())
	o.Set("type", "text/css")
	o.Set("disabled", false)
	media := b.vm.NewObject()
	media.Set("mediaText", "")
	media.Set("length", 0)
	o.Set("media", media)

	o.Set("insertRule", func(call jsvm.FunctionCall) jsvm.Value {
		text := strings.TrimSpace(call.Argument(0).String())
		list := s.list()
		index := 0
		if a := call.Argument(1); !jsvm.IsUndefined(a) {
			index = int(a.ToInteger())
		}
		if index < 0 || index > len(list) {
			panic(b.domException("IndexSizeError", "Failed to execute 'insertRule' on 'CSSStyleSheet': the index is larger than the number of rules"))
		}
		if !validCSSRule(text) {
			panic(b.domException("SyntaxError", "Failed to execute 'insertRule' on 'CSSStyleSheet': failed to parse the rule"))
		}
		next := make([]string, 0, len(list)+1)
		next = append(next, list[:index]...)
		next = append(next, text)
		next = append(next, list[index:]...)
		s.store(next)
		return b.vm.ToValue(index)
	})
	remove := func(call jsvm.FunctionCall) jsvm.Value {
		list := s.list()
		index := int(call.Argument(0).ToInteger())
		if index < 0 || index >= len(list) {
			panic(b.domException("IndexSizeError", "Failed to execute 'deleteRule' on 'CSSStyleSheet': the index is not that of a rule"))
		}
		next := make([]string, 0, len(list)-1)
		next = append(next, list[:index]...)
		next = append(next, list[index+1:]...)
		s.store(next)
		return jsvm.Undefined()
	}
	o.Set("deleteRule", remove)
	o.Set("removeRule", remove)
	o.Set("replaceSync", func(call jsvm.FunctionCall) jsvm.Value {
		s.store(splitCSSRules(call.Argument(0).String()))
		return jsvm.Undefined()
	})
	o.Set("replace", func(call jsvm.FunctionCall) jsvm.Value {
		s.store(splitCSSRules(call.Argument(0).String()))
		return b.resolved(o)
	})
}

// newCSSRule builds the object cssRules has for one rule of sheet.
func (b *binder) newCSSRule(sheet *jsvm.Object, text string) *jsvm.Object {
	r := b.vm.NewObject()
	r.Set("cssText", text)
	r.Set("parentStyleSheet", sheet)
	r.Set("parentRule", jsvm.Null())
	if strings.HasPrefix(text, "@") {
		// The numbers are CSSRule's constants for the at-rules a script
		// tells apart by them; 0 is what the rest have had since the
		// constants stopped being given out.
		typ := 0
		switch name := cssAtRuleName(text); name {
		case "import":
			typ = 3
		case "media":
			typ = 4
		case "font-face":
			typ = 5
		case "keyframes", "-webkit-keyframes":
			typ = 7
		case "supports":
			typ = 12
		}
		r.Set("type", typ)
		return r
	}
	r.Set("type", 1)
	selector := text
	if i := strings.IndexByte(text, '{'); i >= 0 {
		selector = text[:i]
	}
	r.Set("selectorText", strings.TrimSpace(selector))
	r.Set("style", b.vm.NewObject())
	return r
}

// cssAtRuleName returns the name of the at-rule text starts with, lower case
// and without the @.
func cssAtRuleName(text string) string {
	text = strings.TrimPrefix(text, "@")
	end := strings.IndexFunc(text, func(r rune) bool {
		return r != '-' && r != '_' && (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z')
	})
	if end < 0 {
		end = len(text)
	}
	return strings.ToLower(text[:end])
}

// validCSSRule reports whether text has the shape of one rule: an at-rule, or
// a selector and a block that is closed. It does not judge the selector or
// the declarations, so a rule a browser would refuse for those is taken: a
// script that puts its styles in is better served by a rule the cascade then
// ignores than by an exception in the middle of its work.
func validCSSRule(text string) bool {
	if text == "" {
		return false
	}
	rules := splitCSSRules(text)
	if len(rules) != 1 {
		return false
	}
	if strings.HasPrefix(text, "@") {
		return cssAtRuleName(text) != ""
	}
	open := strings.IndexByte(text, '{')
	return open > 0 && strings.TrimSpace(text[:open]) != "" && strings.HasSuffix(text, "}") && cssBlockCloses(text)
}

// cssBlockCloses reports whether every block text opens is closed in it.
func cssBlockCloses(text string) bool {
	depth := 0
	scanCSS(text, func(i int, c byte) bool {
		switch c {
		case '{':
			depth++
		case '}':
			depth--
		}
		return depth >= 0
	})
	return depth == 0
}

// splitCSSRules splits a stylesheet's text into its top-level rules: each
// qualified rule with its block, and each at-rule with its block or up to its
// semicolon. Comments between rules are dropped; a last rule that is never
// closed is kept as it is.
func splitCSSRules(src string) []string {
	var rules []string
	start, depth := 0, 0
	flush := func(end int) {
		if rule := trimCSSComments(src[start:end]); rule != "" {
			rules = append(rules, rule)
		}
		start = end
	}
	scanCSS(src, func(i int, c byte) bool {
		switch c {
		case '{':
			depth++
		case '}':
			if depth > 0 {
				depth--
			}
			if depth == 0 {
				flush(i + 1)
			}
		case ';':
			if depth == 0 {
				flush(i + 1)
			}
		}
		return true
	})
	flush(len(src))
	return rules
}

// trimCSSComments returns rule without the space and the comments before it,
// and without the space after it.
func trimCSSComments(rule string) string {
	for {
		rule = strings.TrimSpace(rule)
		if !strings.HasPrefix(rule, "/*") {
			return rule
		}
		end := strings.Index(rule[2:], "*/")
		if end < 0 {
			return ""
		}
		rule = rule[end+4:]
	}
}

// scanCSS calls visit for each byte of src that is neither in a comment nor
// in a string, with its offset, until visit returns false.
func scanCSS(src string, visit func(i int, c byte) bool) {
	for i := 0; i < len(src); i++ {
		c := src[i]
		switch {
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				return
			}
			i += end + 3
		case c == '"' || c == '\'':
			i++
			for i < len(src) && src[i] != c {
				if src[i] == '\\' {
					i++
				}
				i++
			}
		case c == '\\':
			i++
		default:
			if !visit(i, c) {
				return
			}
		}
	}
}
