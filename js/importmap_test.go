// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"testing"

	"github.com/go-webengine/engine/dom"
)

func importMapOf(t *testing.T, markup string) *importMap {
	t.Helper()
	root, err := dom.Parse(markup)
	if err != nil {
		t.Fatal(err)
	}
	return parseImportMaps(root, "https://site.example/app/index.html")
}

func TestImportMapResolvesSpecifiers(t *testing.T) {
	m := importMapOf(t, `<script type="importmap">{
		"imports": {
			"react": "https://cdn.example/react.js",
			"react/": "https://cdn.example/react/",
			"lib": "./vendor/lib.js",
			"/app/old.js": "/app/new.js",
			"blocked": null,
			"https://other.example/": "https://mirror.example/other/",
			"notslash/": "https://cdn.example/file.js"
		},
		"scopes": {
			"/app/legacy/": { "react": "https://cdn.example/react-16.js" },
			"/app/legacy/deep/": { "react": "https://cdn.example/react-15.js" }
		}
	}</script>`)
	const page = "https://site.example/app/index.html"
	for _, tc := range []struct {
		importer, spec, want string
	}{
		{page, "react", "https://cdn.example/react.js"},
		{page, "react/jsx-runtime", "https://cdn.example/react/jsx-runtime"},
		{page, "lib", "https://site.example/app/vendor/lib.js"},
		{page, "./old.js", "https://site.example/app/new.js"},
		{page, "./other.js", "https://site.example/app/other.js"},
		{page, "../up.js", "https://site.example/up.js"},
		{page, "/root.js", "https://site.example/root.js"},
		{page, "https://elsewhere.example/x.js", "https://elsewhere.example/x.js"},
		{page, "https://other.example/a/b.js", "https://mirror.example/other/a/b.js"},
		{"https://cdn.example/chunks/a.js", "./b.js", "https://cdn.example/chunks/b.js"},
		{"https://site.example/app/legacy/a.js", "react", "https://cdn.example/react-16.js"},
		{"https://site.example/app/legacy/deep/a.js", "react", "https://cdn.example/react-15.js"},
		{"https://site.example/app/legacy/a.js", "lib", "https://site.example/app/vendor/lib.js"},
	} {
		got, ok := m.resolveModuleSpecifier(tc.importer, tc.spec)
		if !ok || got != tc.want {
			t.Errorf("resolve(%q in %q) = %q, %v; want %q", tc.spec, tc.importer, got, ok, tc.want)
		}
	}
	for _, spec := range []string{"vue", "blocked", "react/../../escape.js", "notslash/x", "@scope/name", ""} {
		if got, ok := m.resolveModuleSpecifier(page, spec); ok {
			t.Errorf("resolve(%q) = %q; want it not to resolve", spec, got)
		}
	}
}

func TestNoImportMapLeavesBareSpecifiersUnresolved(t *testing.T) {
	var m *importMap
	if got, ok := m.resolveModuleSpecifier("https://site.example/a/b.js", "./c.js"); !ok || got != "https://site.example/a/c.js" {
		t.Errorf("relative specifier = %q, %v", got, ok)
	}
	if got, ok := m.resolveModuleSpecifier("https://site.example/a/b.js", "react"); ok {
		t.Errorf("bare specifier resolved to %q with no import map", got)
	}
	if importMapOf(t, `<script>var x</script>`) != nil {
		t.Error("a document with no import map has one")
	}
}

func TestImportMapsMergeFirstWins(t *testing.T) {
	m := importMapOf(t, `<script type="importmap">{"imports":{"a":"/1.js"}}</script>
		<script type="importmap">not json</script>
		<script type="importmap" src="/ignored.json"></script>
		<script type="importmap">{"imports":{"a":"/2.js","b":"/b.js"}}</script>`)
	for spec, want := range map[string]string{"a": "https://site.example/1.js", "b": "https://site.example/b.js"} {
		if got, ok := m.resolveModuleSpecifier("https://site.example/", spec); !ok || got != want {
			t.Errorf("resolve(%q) = %q, %v; want %q", spec, got, ok, want)
		}
	}
}
