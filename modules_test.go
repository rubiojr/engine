// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

//go:build !webengine_nojs

package engine

import (
	"context"
	"image"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-webengine/engine/dom"
)

// moduleFixtureServer serves an HTML page whose ES-module entry imports a second
// local module and mutates the DOM, plus the two module files. It is fully
// offline (localhost) and deterministic.
func moduleFixtureServer() *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><head><title>mod</title></head>
<body><div id="app">PLACEHOLDER</div>
<script type="module" src="/entry.js"></script>
</body></html>`))
	})
	mux.HandleFunc("/entry.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		// Static import of a second module + a named export consumed here.
		_, _ = w.Write([]byte(`import { greeting } from "./lib.js";
document.getElementById("app").textContent = greeting + " from module";`))
	})
	mux.HandleFunc("/lib.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write([]byte(`export const greeting = "HELLO";`))
	})
	return httptest.NewServer(mux)
}

// TestModuleGraphExecutesAndMutatesDOM proves the module loader runs an
// ES-module graph end-to-end: the entry module imports a second module and its
// DOM mutation is present in the rendered document.
func TestModuleGraphExecutesAndMutatesDOM(t *testing.T) {
	srv := moduleFixtureServer()
	defer srv.Close()

	e := New()
	e.Client = srv.Client() // reach the httptest server

	doc, err := e.Fetch(context.Background(), srv.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = e.RenderDocument(context.Background(), doc, image.Rect(0, 0, 400, 300))
	if err != nil {
		t.Fatal(err)
	}

	app := findByID(doc.Root, "app")
	if app == nil {
		t.Fatal("no #app node")
	}
	got := strings.TrimSpace(dom.TextContent(app))
	if got != "HELLO from module" {
		t.Fatalf("module DOM mutation not applied: #app = %q, want %q", got, "HELLO from module")
	}
}

// TestInlineModuleExecutes proves an INLINE `<script type=module>` (no src) that
// imports a local module is run, mutating the DOM.
func TestInlineModuleExecutes(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><body><div id="app">x</div>` +
			`<script type="module">import { g } from "/lib.js"; document.getElementById("app").textContent = g;</script>` +
			`</body></html>`))
	})
	mux.HandleFunc("/lib.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write([]byte(`export const g = "INLINE-OK";`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	e := New()
	e.Client = srv.Client()
	doc, err := e.Fetch(context.Background(), srv.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.RenderDocument(context.Background(), doc, image.Rect(0, 0, 300, 200)); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(dom.TextContent(findByID(doc.Root, "app"))); got != "INLINE-OK" {
		t.Fatalf("inline module did not run: #app = %q", got)
	}
}

// TestDynamicScriptTypeModuleSeesLoadEvent covers a real hand-rolled
// ResourceLoader idiom (confirmed live on pkg.go.dev's own loadScript()
// helper): a classic inline script creates a <script>, sets its type via the
// PROPERTY (`s.type = 'module'`, not setAttribute), sets its src, and appends
// it — and the module's own top-level code (a genuine ES module: it imports a
// second file, which only the module loader, not a plain classic-script
// run, can resolve) registers a window "load" listener. Two separate,
// causally-linked bugs had to both be fixed for this to work: the missing
// generic `.type` accessor (without it, the property assignment never touched
// the real attribute, so the module pass never recognised the script
// as a module at all — it silently ran as an ordinary classic script instead,
// where the bare `import` below would itself throw a SyntaxError) and
// settle()'s ordering (window "load" — a one-shot event — used to fire before
// the module pass ran, so even a correctly-recognised module's own
// "load" listener registered too late to ever be called).
func TestDynamicScriptTypeModuleSeesLoadEvent(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><body><div id="app">x</div><script>
			var s = document.createElement('script');
			s.type = 'module';
			s.src = '/mod.js';
			document.head.appendChild(s);
		</script></body></html>`))
	})
	mux.HandleFunc("/mod.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write([]byte(`import { text } from "/lib.js";
			window.addEventListener('load', function() {
				document.getElementById('app').textContent = text;
			});`))
	})
	mux.HandleFunc("/lib.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write([]byte(`export const text = "LOADED";`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	e := New()
	e.Client = srv.Client()
	doc, err := e.Fetch(context.Background(), srv.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.RenderDocument(context.Background(), doc, image.Rect(0, 0, 300, 200)); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(dom.TextContent(findByID(doc.Root, "app"))); got != "LOADED" {
		t.Fatalf("dynamically-created module script's load listener did not fire: #app = %q, want %q", got, "LOADED")
	}
}

// TestModuleFetch404Fallback covers the fetch-failure path: a module whose
// import is missing (404) does not run, and the DOM is left as it was.
func TestModuleFetch404Fallback(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><body><div id="app">keep</div>` +
			`<script type="module" src="/entry.js"></script></body></html>`))
	})
	mux.HandleFunc("/entry.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write([]byte(`import "/does-not-exist.js"; document.getElementById("app").textContent = "ran";`))
	})
	// /does-not-exist.js is intentionally unhandled -> 404.
	srv := httptest.NewServer(mux)
	defer srv.Close()

	e := New()
	e.Client = srv.Client()
	doc, err := e.Fetch(context.Background(), srv.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.RenderDocument(context.Background(), doc, image.Rect(0, 0, 200, 100)); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(dom.TextContent(findByID(doc.Root, "app"))); got != "keep" {
		t.Fatalf("a module with a missing import should leave the DOM untouched: #app = %q", got)
	}
}

// TestModuleGraphDisabledJS confirms the module path is gated by DisableJS: with
// JS off, the module graph does not run and the DOM is untouched.
func TestModuleGraphDisabledJS(t *testing.T) {
	srv := moduleFixtureServer()
	defer srv.Close()

	e := New()
	e.Client = srv.Client()
	e.DisableJS = true

	doc, err := e.Fetch(context.Background(), srv.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = e.RenderDocument(context.Background(), doc, image.Rect(0, 0, 400, 300)); err != nil {
		t.Fatal(err)
	}
	app := findByID(doc.Root, "app")
	if got := strings.TrimSpace(dom.TextContent(app)); got != "PLACEHOLDER" {
		t.Fatalf("DisableJS should leave the module DOM untouched: #app = %q", got)
	}
}

// TestClassicScriptUnaffectedByModulePath confirms a page with only a classic
// script behaves identically (no module bundling triggered).
func TestClassicScriptUnaffectedByModulePath(t *testing.T) {
	src := `<html><head><title>t</title></head><body><div id="app">before</div>` +
		`<script>document.getElementById('app').textContent='after';</script></body></html>`
	_, _, err := New().RenderHTML(context.Background(), src, "https://example.com/", image.Rect(0, 0, 200, 100))
	if err != nil {
		t.Fatal(err)
	}
	// Re-parse+render to read the mutated node deterministically.
	doc, _ := parseDoc(src)
	if _, _, err := New().RenderDocument(context.Background(), doc, image.Rect(0, 0, 200, 100)); err != nil {
		t.Fatal(err)
	}
	app := findByID(doc.Root, "app")
	if got := strings.TrimSpace(dom.TextContent(app)); got != "after" {
		t.Fatalf("classic script path changed: #app = %q, want %q", got, "after")
	}
}

// TestModuleBareSpecifierFallback proves a module that imports a bare
// specifier the page has no import map for fails gracefully: no panic, and
// the DOM unchanged.
func TestModuleBareSpecifierFallback(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><body><div id="app">keep</div>` +
			`<script type="module" src="/e.js"></script></body></html>`))
	})
	mux.HandleFunc("/e.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write([]byte(`import x from "totally-bare-specifier"; x(); document.getElementById("app").textContent = "ran";`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	e := New()
	e.Client = srv.Client()
	doc, err := e.Fetch(context.Background(), srv.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.RenderDocument(context.Background(), doc, image.Rect(0, 0, 200, 100)); err != nil {
		t.Fatal(err)
	}
	app := findByID(doc.Root, "app")
	if got := strings.TrimSpace(dom.TextContent(app)); got != "keep" {
		t.Fatalf("a module that cannot be linked should leave the DOM untouched: #app = %q", got)
	}
}

// TestModuleImportMapEndToEnd renders a page whose module takes a library
// by the name its import map gives it, the way an app built against
// "react" does.
func TestModuleImportMapEndToEnd(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><head><script type="importmap">{"imports":{"lib":"/vendor/lib.js"}}</script></head>` +
			`<body><div id="app">x</div><script type="module" src="/assets/entry.js"></script></body></html>`))
	})
	mux.HandleFunc("/assets/entry.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write([]byte(`import { name } from "lib";
			import("./" + "chunk.js").then(function (m) { document.getElementById("app").textContent = name + " " + m.where; });`))
	})
	mux.HandleFunc("/assets/chunk.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write([]byte(`export const where = new URL(import.meta.url).pathname;`))
	})
	mux.HandleFunc("/vendor/lib.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write([]byte(`export const name = "LIB";`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	e := New()
	e.Client = srv.Client()
	doc, err := e.Fetch(context.Background(), srv.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.RenderDocument(context.Background(), doc, image.Rect(0, 0, 200, 100)); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(dom.TextContent(findByID(doc.Root, "app"))); got != "LIB /assets/chunk.js" {
		t.Fatalf("#app = %q, want %q", got, "LIB /assets/chunk.js")
	}
}

// TestModuleTemplateImportIsFetched is the regression test for a dynamic
// import whose specifier is a template with its variable part first, such
// as a locale's directory. A bundler takes that shape for a glob, and the one
// the engine once used walked the host's real file system from its root for
// it. Modules are not bundled: the import is a fetch of the address it names
// when it runs, and nothing looks at a directory.
func TestModuleTemplateImportIsFetched(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><body><div id="app">x</div><script type="module" src="/entry.js"></script></body></html>`))
	})
	mux.HandleFunc("/entry.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write([]byte("const id = 'a'; import(`./${id}/index.js`).then(function (m) { document.getElementById('app').textContent = m.locale; });"))
	})
	mux.HandleFunc("/a/index.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write([]byte(`export const locale = "A";`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	e := New()
	e.Client = srv.Client()
	doc, err := e.Fetch(context.Background(), srv.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, _, err := e.RenderDocument(context.Background(), doc, image.Rect(0, 0, 200, 100)); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("the render took %s", elapsed)
	}
	if got := strings.TrimSpace(dom.TextContent(findByID(doc.Root, "app"))); got != "A" {
		t.Fatalf("#app = %q, want %q", got, "A")
	}
}
