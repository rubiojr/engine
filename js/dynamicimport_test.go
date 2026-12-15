// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-webengine/engine/dom"
)

// A classic script may call import(), unlike the import and export
// declarations of a module: webpack's and Turbopack's runtimes, shipped as
// plain <script src>, load their chunks with it (engine#412, engine#413).
// The specifier resolves against the script's own address, not the page's.
func TestClassicScriptImports(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/packs/runtime.js":
			w.Write([]byte(`import("./chunk.js").then(function(m) {
				document.body.setAttribute('data-result', m.value);
			});`))
		case "/packs/chunk.js":
			w.Write([]byte(`export const value = "chunk-loaded";`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	htmlSrc := `<html><body><script src="` + srv.URL + `/packs/runtime.js"></script></body></html>`
	root, err := dom.Parse(htmlSrc)
	if err != nil {
		t.Fatal(err)
	}
	var logs []string
	res := Run(root, Options{
		PageURL: srv.URL + "/",
		Client:  http.DefaultClient,
		Timeout: 5 * time.Second,
		Log:     func(s string) { logs = append(logs, s) },
	})
	if res.ScriptsFailed != 0 {
		t.Fatalf("the script failed: res=%+v logs=%v", res, logs)
	}
	if got := dom.Find(root, "body").Attr["data-result"]; got != "chunk-loaded" {
		t.Fatalf("data-result = %q, want %q (the dynamically-imported chunk's own export) logs=%v", got, "chunk-loaded", logs)
	}
}

// Async generators and for-await-of run as they are written (engine#412).
func TestAsyncGeneratorAndForAwait(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
	}))
	defer srv.Close()

	src := `
		async function* g() {
			for await (const x of [Promise.resolve(1), Promise.resolve(2)]) {
				yield await x;
			}
		}
		(async function() {
			let sum = 0;
			for await (const v of g()) { sum += v; }
			document.body.setAttribute('data-sum', String(sum));
		})();
	`
	root, err := dom.Parse(`<html><body><script>` + src + `</script></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	var logs []string
	res := Run(root, Options{PageURL: srv.URL + "/", Client: srv.Client(), Timeout: 2 * time.Second, Log: func(s string) { logs = append(logs, s) }})
	if res.ScriptsFailed != 0 {
		t.Fatalf("the script failed: res=%+v logs=%v", res, logs)
	}
	if got := dom.Find(root, "body").Attr["data-sum"]; got != "3" {
		t.Fatalf("data-sum = %q, want %q logs=%v", got, "3", logs)
	}
}

// FuzzCompileScript feeds arbitrary bytes to the parser a fetched script
// reaches first. It is untrusted web content: the parser may refuse it, and
// must not panic.
func FuzzCompileScript(f *testing.F) {
	seeds := []string{
		`import("./chunk.js").then(function(m){ return m.value; });`,
		`async function* g(){ for await (const x of y) { yield await x; } }`,
		`this is not valid JS at all {{{`,
		``,
		`import(`,
		`import("` + string([]byte{0}) + `")`,
		`/* unterminated`,
		`'use strict'; import(/* webpackChunkName: "x" */ "./y.js");`,
		`export default import("./x.js");`,
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		_, _ = compileScript("inline#1", src)
	})
}

// A script that imports nothing needs no HTTP client.
func TestClassicScriptWithoutImportsNeedsNoClient(t *testing.T) {
	root, err := dom.Parse(`<html><body><script>document.body.setAttribute('data-ok', '1');</script></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	res := Run(root, Options{PageURL: testURL, Timeout: time.Second})
	if res.ScriptsFailed != 0 || res.ScriptsRun != 1 {
		t.Fatalf("res=%+v", res)
	}
	if got := dom.Find(root, "body").Attr["data-ok"]; got != "1" {
		t.Fatalf("data-ok = %q, want 1", got)
	}
}

// A script that does not parse fails, and nothing else does.
func TestMalformedScriptFails(t *testing.T) {
	root, err := dom.Parse(`<html><body><script>this is not valid JS at all {{{</script></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	var logs []string
	res := Run(root, Options{PageURL: testURL, Timeout: 2 * time.Second, Log: func(s string) { logs = append(logs, s) }})
	if res.ScriptsFailed != 1 {
		t.Fatalf("the malformed script did not fail: res=%+v logs=%v", res, logs)
	}
}

// Without an HTTP client there is nothing to import from: the script runs,
// and its import() rejects.
func TestImportWithoutClientRejects(t *testing.T) {
	root, err := dom.Parse(`<html><body><script>
		document.body.setAttribute('data-ran', '1');
		import("./x.js").catch(function(e){ document.body.setAttribute('data-outcome', e instanceof TypeError ? 'TypeError' : String(e)); });
	</script></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	res := Run(root, Options{PageURL: testURL, Timeout: time.Second})
	if res.ScriptsFailed != 0 || res.ScriptsRun != 1 {
		t.Fatalf("res=%+v", res)
	}
	body := dom.Find(root, "body")
	if got := body.Attr["data-ran"]; got != "1" {
		t.Errorf("data-ran = %q, want 1", got)
	}
	if got := body.Attr["data-outcome"]; got != "TypeError" {
		t.Errorf("data-outcome = %q, want TypeError", got)
	}
}

// The specifier of an import() is often known only when it runs:
// `await import(route.module)` is what github.com's own Support app does
// (engine#412, engine#413).
func TestDynamicImportWithVariableSpecifier(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/packs/runtime.js":
			w.Write([]byte(`
				function loadRouteModule(route) { return import(route.module); }
				loadRouteModule({module: "./chunk.js"}).then(function(m) {
					document.body.setAttribute('data-result', m.value);
				});
			`))
		case "/packs/chunk.js":
			w.Write([]byte(`export const value = "chunk-loaded";`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	htmlSrc := `<html><body><script src="` + srv.URL + `/packs/runtime.js"></script></body></html>`
	root, err := dom.Parse(htmlSrc)
	if err != nil {
		t.Fatal(err)
	}
	var logs []string
	res := Run(root, Options{
		PageURL: srv.URL + "/",
		Client:  http.DefaultClient,
		Timeout: 5 * time.Second,
		Log:     func(s string) { logs = append(logs, s) },
	})
	if res.ScriptsFailed != 0 {
		t.Fatalf("the script failed: res=%+v logs=%v", res, logs)
	}
	if got := dom.Find(root, "body").Attr["data-result"]; got != "chunk-loaded" {
		t.Fatalf("data-result = %q, want %q logs=%v", got, "chunk-loaded", logs)
	}
}

// Two imports of one address fetch it once and get the same module, as
// when the routes of a page share a vendor chunk.
func TestDynamicImportFetchesSharedChunkOnce(t *testing.T) {
	var chunkFetches int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/packs/entry.js":
			// The second import is nested in the first, so that their order
			// does not depend on how microtasks are drained.
			w.Write([]byte(`function load(route){ return import(route.module); }
				load({module:"./shared.js"}).then(function(m1){
					load({module:"./shared.js"}).then(function(m2){
						document.body.setAttribute('data-same', String(m1.id === m2.id));
					});
				});`))
		case "/packs/shared.js":
			atomic.AddInt32(&chunkFetches, 1)
			w.Write([]byte(`export const id = {};`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	htmlSrc := `<html><body><script src="` + srv.URL + `/packs/entry.js"></script></body></html>`
	root, err := dom.Parse(htmlSrc)
	if err != nil {
		t.Fatal(err)
	}
	var logs []string
	res := Run(root, Options{PageURL: srv.URL + "/", Client: http.DefaultClient, Timeout: 5 * time.Second, Log: func(s string) { logs = append(logs, s) }})
	if res.ScriptsFailed != 0 {
		t.Fatalf("res=%+v logs=%v", res, logs)
	}
	if got := atomic.LoadInt32(&chunkFetches); got != 1 {
		t.Fatalf("shared.js fetched %d times, want once", got)
	}
	if got := dom.Find(root, "body").Attr["data-same"]; got != "true" {
		t.Fatalf("data-same = %q, want %q: both imports give the same module", got, "true")
	}
}

// Modules that import each other dynamically resolve: neither import
// waits on the other for ever.
func TestDynamicImportCycleEnds(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/packs/entry.js":
			w.Write([]byte(`import("./a.js").then(function(m){ document.body.setAttribute('data-ok', '1'); });`))
		case "/packs/a.js":
			w.Write([]byte(`import("./b.js"); export const a = 1;`))
		case "/packs/b.js":
			w.Write([]byte(`import("./a.js"); export const b = 2;`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	htmlSrc := `<html><body><script src="` + srv.URL + `/packs/entry.js"></script></body></html>`
	root, err := dom.Parse(htmlSrc)
	if err != nil {
		t.Fatal(err)
	}
	var logs []string
	res := Run(root, Options{PageURL: srv.URL + "/", Client: http.DefaultClient, Timeout: 5 * time.Second, Log: func(s string) { logs = append(logs, s) }})
	if res.ScriptsFailed != 0 {
		t.Fatalf("res=%+v logs=%v", res, logs)
	}
	if got := dom.Find(root, "body").Attr["data-ok"]; got != "1" {
		t.Fatalf("data-ok = %q, want 1 logs=%v", got, logs)
	}
}

// An import() of a module that is not there rejects, as in a browser.
func TestDynamicImportOfMissingModuleRejects(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
	}))
	defer srv.Close()

	root, err := dom.Parse(`<html><body><script>
		function loadRouteModule(route) { return import(route.module); }
		loadRouteModule({module: "./missing.js"}).then(
			function(){ document.body.setAttribute('data-outcome', 'resolved'); },
			function(){ document.body.setAttribute('data-outcome', 'rejected'); }
		);
	</script></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	var logs []string
	res := Run(root, Options{PageURL: srv.URL + "/", Client: http.DefaultClient, Timeout: 5 * time.Second, Log: func(s string) { logs = append(logs, s) }})
	if res.ScriptsFailed != 0 {
		t.Fatalf("res=%+v logs=%v", res, logs)
	}
	if got := dom.Find(root, "body").Attr["data-outcome"]; got != "rejected" {
		t.Fatalf("data-outcome = %q, want %q logs=%v", got, "rejected", logs)
	}
}

// FuzzImportModule feeds arbitrary bytes as the text of a module. A module
// the VM refuses, or that throws, is an error of importModule, never a
// panic.
func FuzzImportModule(f *testing.F) {
	seeds := []string{
		`export const value = 1;`,
		`this is not valid JS at all {{{`,
		``,
		`await 1; export default 2;`,
		`import "./x.js";`,
		`export default function(){};`,
		`import("./x.js");`,
		`async function* g(){ for await (const x of y) {} }`,
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, body string) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(body))
		}))
		defer srv.Close()

		root, err := dom.Parse(`<html><body></body></html>`)
		if err != nil {
			t.Fatal(err)
		}
		sess := Begin(root, Options{PageURL: srv.URL + "/", Client: srv.Client(), Timeout: time.Second})
		defer sess.Close()
		_ = sess.b.importModule(srv.URL + "/x.js")
	})
}
