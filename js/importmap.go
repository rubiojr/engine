// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"encoding/json"
	"net/url"
	"sort"
	"strings"

	"github.com/go-webengine/engine/dom"
)

// importMap is a document's import map (HTML Standard §8.1.5.2): where its
// modules' bare specifiers are, such as "react" for
// "https://cdn.example/react.js". Without one a bare specifier names nothing.
type importMap struct {
	// imports maps a specifier, or a prefix of one that ends in "/", to an
	// address. An empty address blocks the specifier.
	imports map[string]string
	// scopes holds the maps that apply only to the modules under a URL, by
	// that URL, and scopeOrder their URLs, the longest first.
	scopes     map[string]map[string]string
	scopeOrder []string
}

// parseImportMaps reads the document's <script type="importmap"> elements,
// their addresses resolved against base. Where two maps give the same
// specifier the first one stands, as the standard's merge has it. It returns
// nil for a document that has none.
func parseImportMaps(root *dom.Node, base string) *importMap {
	var m *importMap
	var walk func(n *dom.Node)
	walk = func(n *dom.Node) {
		if n.Type == dom.Element && n.Tag == "script" {
			if typ, ok := n.Attribute("type"); ok && strings.EqualFold(strings.TrimSpace(typ), "importmap") {
				if _, external := n.Attribute("src"); !external {
					if m == nil {
						m = &importMap{imports: map[string]string{}, scopes: map[string]map[string]string{}}
					}
					m.merge(scriptText(n), base)
				}
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
	if m == nil {
		return nil
	}
	for scope := range m.scopes {
		m.scopeOrder = append(m.scopeOrder, scope)
	}
	sort.Slice(m.scopeOrder, func(i, j int) bool {
		a, b := m.scopeOrder[i], m.scopeOrder[j]
		if len(a) != len(b) {
			return len(a) > len(b)
		}
		return a > b
	})
	return m
}

// scriptText is the text of a <script> element.
func scriptText(n *dom.Node) string {
	var sb strings.Builder
	for _, c := range n.Children {
		if c.Type == dom.Text {
			sb.WriteString(c.Text)
		}
	}
	return sb.String()
}

// merge adds one map's JSON to m. A map that is not JSON, or not of the
// expected shape, adds nothing: a browser reports it and goes on without.
func (m *importMap) merge(src, base string) {
	var raw struct {
		Imports map[string]json.RawMessage            `json:"imports"`
		Scopes  map[string]map[string]json.RawMessage `json:"scopes"`
	}
	if json.Unmarshal([]byte(src), &raw) != nil {
		return
	}
	add := func(to map[string]string, from map[string]json.RawMessage) {
		for key, value := range from {
			if key == "" {
				continue
			}
			if abs, ok := urlLikeSpecifier(base, key); ok {
				key = abs
			}
			if _, taken := to[key]; taken {
				continue
			}
			// An address that is not a string, or not a URL, blocks the
			// specifier rather than leaving it to a wider rule.
			to[key] = ""
			var address string
			if json.Unmarshal(value, &address) != nil {
				continue
			}
			abs, ok := urlLikeSpecifier(base, address)
			if !ok || strings.HasSuffix(key, "/") && !strings.HasSuffix(abs, "/") {
				continue
			}
			to[key] = abs
		}
	}
	add(m.imports, raw.Imports)
	for scope, imports := range raw.Scopes {
		abs, ok := resolveURL(base, scope)
		if !ok {
			continue
		}
		if m.scopes[abs] == nil {
			m.scopes[abs] = map[string]string{}
		}
		add(m.scopes[abs], imports)
	}
}

// urlLikeSpecifier resolves a specifier that is written as a URL: one that
// starts with "/", "./" or "../", against base, or an absolute URL. A bare
// specifier, such as "react" or "@scope/name", is not one.
func urlLikeSpecifier(base, spec string) (string, bool) {
	if strings.HasPrefix(spec, "/") || strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../") {
		return resolveURL(base, spec)
	}
	u, err := url.Parse(spec)
	if err != nil || u.Scheme == "" || (u.Host == "" && u.Opaque == "" && u.Path == "") {
		return "", false
	}
	return u.String(), true
}

// resolveModuleSpecifier is the address of the module a specifier names in
// the module at importer (HTML Standard, "resolve a module specifier"): what
// the import map gives for it, the most specific scope first, and otherwise
// the specifier itself when it is written as a URL.
func (m *importMap) resolveModuleSpecifier(importer, spec string) (string, bool) {
	abs, isURL := urlLikeSpecifier(importer, spec)
	normalized := spec
	if isURL {
		normalized = abs
	}
	if m != nil {
		for _, scope := range m.scopeOrder {
			if scope == importer || strings.HasSuffix(scope, "/") && strings.HasPrefix(importer, scope) {
				if address, found, ok := matchImport(m.scopes[scope], normalized, isURL); found {
					return address, ok
				}
			}
		}
		if address, found, ok := matchImport(m.imports, normalized, isURL); found {
			return address, ok
		}
	}
	return abs, isURL
}

// matchImport looks a specifier up in one map of an import map. found says
// that the map has a rule for it, and ok that the rule gives an address: a
// rule can also block a specifier.
func matchImport(imports map[string]string, normalized string, isURL bool) (address string, found, ok bool) {
	if address, found := imports[normalized]; found {
		return address, true, address != ""
	}
	best := ""
	for key := range imports {
		if strings.HasSuffix(key, "/") && strings.HasPrefix(normalized, key) && len(key) > len(best) {
			best = key
		}
	}
	if best == "" || isURL && !specialScheme(normalized) {
		return "", false, false
	}
	prefix := imports[best]
	if prefix == "" {
		return "", true, false
	}
	address, resolved := resolveURL(prefix, normalized[len(best):])
	// What follows the prefix may not climb out of it with "../".
	if !resolved || !strings.HasPrefix(address, prefix) {
		return "", true, false
	}
	return address, true, true
}

// specialScheme reports whether a URL has one of the URL Standard's special
// schemes: only those take part in an import map's prefix rules.
func specialScheme(address string) bool {
	scheme, _, _ := strings.Cut(address, ":")
	switch strings.ToLower(scheme) {
	case "http", "https", "file", "ftp", "ws", "wss":
		return true
	}
	return false
}
