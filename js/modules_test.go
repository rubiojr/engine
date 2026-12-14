// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-webengine/engine/dom"
)

// moduleSite serves files by path and counts how often each was asked for.
type moduleSite struct {
	*httptest.Server
	mu   sync.Mutex
	hits map[string]int
}

func newModuleSite(t *testing.T, files map[string]string) *moduleSite {
	t.Helper()
	site := &moduleSite{hits: map[string]int{}}
	site.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		site.mu.Lock()
		site.hits[r.URL.Path]++
		site.mu.Unlock()
		body, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(site.Close)
	return site
}

func (s *moduleSite) asked(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[path]
}

// runModules runs the scripts of a page at the site's /app/ and returns its
// body, whose attributes the scripts report through, and the engine's log.
func runModules(t *testing.T, site *moduleSite, markup string) (body *dom.Node, logs []string) {
	t.Helper()
	root, err := dom.Parse(`<html><head></head><body>` + markup + `</body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	Run(root, Options{
		PageURL: site.URL + "/app/", Client: site.Client(), Timeout: 10 * time.Second,
		Log: func(s string) { logs = append(logs, s) },
	})
	return dom.Find(root, "body"), logs
}

func wantAttr(t *testing.T, body *dom.Node, logs []string, name, want string) {
	t.Helper()
	if got := body.Attr[name]; got != want {
		t.Errorf("%s = %q, want %q\nlogs: %s", name, got, want, strings.Join(logs, "\n"))
	}
}

const report = `function report(k, v) { document.body.setAttribute(k, String(v)); }`

func TestModuleGraphRunsInOrder(t *testing.T) {
	site := newModuleSite(t, map[string]string{
		"/app/entry.js": `import { greeting } from "./lib.js";
			import def, * as ns from "./lib.js";
			import "./side.js";
			document.body.setAttribute("data-order", window.order.join(","));
			document.body.setAttribute("data-greeting", greeting + "|" + def() + "|" + Object.keys(ns).sort());`,
		"/app/lib.js":  `(window.order = window.order || []).push("lib"); export const greeting = "HELLO"; export default function () { return "default"; }`,
		"/app/side.js": `window.order.push("side");`,
	})
	body, logs := runModules(t, site, `<script type="module" src="entry.js"></script>
		<script>(window.order = window.order || []).push("classic");</script>`)
	wantAttr(t, body, logs, "data-order", "classic,lib,side")
	wantAttr(t, body, logs, "data-greeting", "HELLO|default|default,greeting")
}

func TestInlineModuleImportsFromThePage(t *testing.T) {
	site := newModuleSite(t, map[string]string{"/app/lib.js": `export const g = "INLINE-OK";`})
	body, logs := runModules(t, site,
		`<script type="module">import { g } from "./lib.js"; document.body.setAttribute("data-g", g + "|" + (document.currentScript === null));</script>`)
	wantAttr(t, body, logs, "data-g", "INLINE-OK|true")
}

// Two scripts that import a module, and a dynamic import of it from a
// third place, all get the same module, evaluated once.
func TestModuleIsEvaluatedOnceAndShared(t *testing.T) {
	site := newModuleSite(t, map[string]string{
		"/app/state.js": `window.evaluated = (window.evaluated || 0) + 1; export let count = 0; export function inc() { count++; }`,
		"/app/a.js":     `import { inc } from "./state.js"; inc();`,
		"/app/b.js":     `import { inc, count } from "./state.js"; inc(); document.body.setAttribute("data-live", count);`,
		"/app/c.js": `import("./state.js").then(function (m) {
			m.inc(); document.body.setAttribute("data-count", m.count + "/" + window.evaluated); });`,
	})
	body, logs := runModules(t, site, `<script type="module" src="a.js"></script>
		<script type="module" src="b.js"></script><script type="module" src="c.js"></script>
		<script>import("./state.js").then(function (m) { document.body.setAttribute("data-classic", typeof m.inc + "/" + window.evaluated); });</script>`)
	wantAttr(t, body, logs, "data-live", "2")
	wantAttr(t, body, logs, "data-count", "3/1")
	wantAttr(t, body, logs, "data-classic", "function/1")
	if n := site.asked("/app/state.js"); n != 1 {
		t.Errorf("state.js was fetched %d times, want once", n)
	}
}

// A module's address is its own: a relative import() and import.meta.url
// resolve from the module they are written in, not from the page. This is
// what a webpack runtime's import("./" + chunk) needs.
func TestModuleSpecifiersResolveFromTheModule(t *testing.T) {
	site := newModuleSite(t, map[string]string{
		"/assets/runtime.js": `export function load(name) { return import("./" + name); }
			export const self = import.meta.url;
			export const sibling = new URL("./chunk.js", import.meta.url).pathname;`,
		"/assets/chunk.js": `import { self } from "./runtime.js"; export const where = "assets:" + (self === new URL("./runtime.js", import.meta.url).href);`,
		"/app/chunk.js":    `export const where = "app";`,
	})
	body, logs := runModules(t, site, `<script type="module">
		import { load, self, sibling } from "../assets/runtime.js";
		`+report+`
		report("data-self", new URL(self).pathname + "|" + sibling + "|" + new URL(import.meta.url).pathname);
		load("chunk.js").then(function (m) { report("data-where", m.where); });
	</script>`)
	wantAttr(t, body, logs, "data-self", "/assets/runtime.js|/assets/chunk.js|/app/")
	wantAttr(t, body, logs, "data-where", "assets:true")
	if n := site.asked("/app/chunk.js"); n != 0 {
		t.Errorf("the page's chunk.js was fetched %d times: the import resolved from the page", n)
	}
}

func TestImportMapNamesBareSpecifiers(t *testing.T) {
	site := newModuleSite(t, map[string]string{
		"/vendor/react.js":         `export default { name: "react" }; export function useState() { return "state"; }`,
		"/vendor/react/runtime.js": `import React from "react"; export const jsx = "jsx of " + React.name;`,
		"/app/entry.js": `import React, { useState } from "react"; import { jsx } from "react/runtime.js";
			document.body.setAttribute("data-react", React.name + "|" + useState() + "|" + jsx);`,
	})
	body, logs := runModules(t, site, `<script type="importmap">{"imports": {"react": "/vendor/react.js", "react/": "/vendor/react/"}}</script>
		<script type="module" src="entry.js"></script>
		<script type="module">import("react").then(function (m) { document.body.setAttribute("data-dynamic", m.default.name); });</script>`)
	wantAttr(t, body, logs, "data-react", "react|state|jsx of react")
	wantAttr(t, body, logs, "data-dynamic", "react")
	if n := site.asked("/vendor/react.js"); n != 1 {
		t.Errorf("react.js was fetched %d times, want once", n)
	}
}

func TestModuleCycleEnds(t *testing.T) {
	site := newModuleSite(t, map[string]string{
		"/app/a.js": `import { b } from "./b.js"; export function a() { return "a"; } export const fromB = b();`,
		"/app/b.js": `import { a } from "./a.js"; export function b() { return "b sees " + a(); }`,
	})
	body, logs := runModules(t, site,
		`<script type="module">import { fromB } from "./a.js"; document.body.setAttribute("data-cycle", fromB);</script>`)
	wantAttr(t, body, logs, "data-cycle", "b sees a")
}

// One module script that fails does not take the others with it, as when
// all of a page's modules were one script.
func TestFailingModuleScriptLeavesTheOthers(t *testing.T) {
	site := newModuleSite(t, map[string]string{
		"/app/throws.js": `document.body.setAttribute("data-first", "ran"); throw new Error("boom");`,
		"/app/syntax.js": `this is not a module {{{`,
		"/app/bare.js":   `import x from "no-such-package"; document.body.setAttribute("data-bare", "ran");`,
		"/app/gone.js":   `import "./missing.js"; document.body.setAttribute("data-gone", "ran");`,
		"/app/last.js":   `document.body.setAttribute("data-last", "ran");`,
	})
	var markup strings.Builder
	for _, name := range []string{"throws", "syntax", "bare", "gone", "absent", "last"} {
		markup.WriteString(`<script type="module" src="` + name + `.js" data-name="` + name + `"></script>`)
	}
	markup.WriteString(`<script>document.querySelectorAll("script[data-name]").forEach(function (s) {
		s.onerror = function () { document.body.setAttribute("data-error-" + s.getAttribute("data-name"), "yes"); };
	});</script>`)
	body, logs := runModules(t, site, markup.String())
	wantAttr(t, body, logs, "data-first", "ran")
	wantAttr(t, body, logs, "data-last", "ran")
	for _, name := range []string{"data-bare", "data-gone"} {
		if _, ran := body.Attr[name]; ran {
			t.Errorf("%s is set: a module ran though one of its imports could not be had", name)
		}
	}
	// A script that cannot be fetched or read hears of it; one that throws
	// does not.
	wantAttr(t, body, logs, "data-error-absent", "yes")
	wantAttr(t, body, logs, "data-error-syntax", "yes")
	wantAttr(t, body, logs, "data-error-throws", "")
	for _, want := range []string{"boom", "no-such-package", "missing.js", "absent.js"} {
		if !strings.Contains(strings.Join(logs, "\n"), want) {
			t.Errorf("the log does not mention %q:\n%s", want, strings.Join(logs, "\n"))
		}
	}
}

func TestFailedDynamicImportRejects(t *testing.T) {
	site := newModuleSite(t, map[string]string{
		"/app/throws.js": `throw new Error("boom");`,
	})
	body, logs := runModules(t, site, `<script type="module">
		`+report+`
		import("./missing.js").then(function () { report("data-missing", "resolved"); }, function (e) { report("data-missing", "rejected"); });
		import("./throws.js").then(function () { report("data-throws", "resolved"); }, function (e) { report("data-throws", e.message); });
		import("./throws.js").catch(function (e) { report("data-again", e.message); });
		import("bare").catch(function (e) { report("data-bare", e instanceof TypeError); });
	</script>`)
	wantAttr(t, body, logs, "data-missing", "rejected")
	wantAttr(t, body, logs, "data-throws", "boom")
	wantAttr(t, body, logs, "data-again", "boom")
	wantAttr(t, body, logs, "data-bare", "true")
}

// A nomodule script is for browsers without modules.
func TestNoModuleScriptDoesNotRun(t *testing.T) {
	site := newModuleSite(t, nil)
	body, logs := runModules(t, site, `<script nomodule>document.body.setAttribute("data-legacy", "ran");</script>
		<script type="module">document.body.setAttribute("data-modern", "ran");</script>`)
	wantAttr(t, body, logs, "data-modern", "ran")
	wantAttr(t, body, logs, "data-legacy", "")
}

// A module script a script adds later runs too, once.
func TestModuleScriptAddedByAScript(t *testing.T) {
	site := newModuleSite(t, map[string]string{
		"/app/late.js": `import { n } from "./lib.js"; document.body.setAttribute("data-late", (document.body.getAttribute("data-late") || "") + n);`,
		"/app/lib.js":  `export const n = "x";`,
	})
	body, logs := runModules(t, site, `<script>
		var s = document.createElement("script"); s.type = "module"; s.src = "late.js";
		s.onload = function () { document.body.setAttribute("data-onload", "yes"); };
		document.head.appendChild(s);
	</script>`)
	wantAttr(t, body, logs, "data-late", "x")
	wantAttr(t, body, logs, "data-onload", "yes")
}

// Without a client nothing can be fetched: a module that imports nothing
// still runs, and one that does fails without taking the session down.
func TestModulesWithoutAClient(t *testing.T) {
	root, err := dom.Parse(`<html><body><script type="module">document.body.setAttribute("data-a", "ran");</script>
		<script type="module" src="https://site.example/x.js"></script>
		<script type="module">import "./y.js"; document.body.setAttribute("data-b", "ran");</script></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	res := Run(root, Options{PageURL: "https://site.example/", Timeout: time.Second})
	body := dom.Find(root, "body")
	if body.Attr["data-a"] != "ran" || body.Attr["data-b"] != "" {
		t.Errorf("attributes = %v", body.Attr)
	}
	if res.ScriptsRun != 1 || res.ScriptsFailed != 2 {
		t.Errorf("run %d, failed %d; want 1 and 2", res.ScriptsRun, res.ScriptsFailed)
	}
}

func TestStaticImports(t *testing.T) {
	src := `import a from "./a.js";
import {b as c, d} from './b.js'
import * as ns from "./ns.js";import"./min.js";import{x}from"./x.js";export*from"./star.js";export{y as z}from"./re.js"
export * as all from "./all.js";
import def, {named} from "pkg/sub";
const lazy = () => import("./lazy.js");
const s = "nothing from here";
export const from = 1;
/* comment */import "./after-comment.js";
import "./a.js";`
	want := []string{"./a.js", "./b.js", "./ns.js", "./min.js", "./x.js", "./star.js", "./re.js", "./all.js", "pkg/sub", "./after-comment.js"}
	if got := staticImports(src); !reflect.DeepEqual(got, want) {
		t.Errorf("staticImports =\n %q\nwant\n %q", got, want)
	}
}

// The static graph is fetched ahead, several modules at a time: a chain of
// slow modules takes about as long as its longest link per level, not the
// sum of all of them.
func TestModuleGraphIsFetchedAhead(t *testing.T) {
	const leaves, delay = 6, 150 * time.Millisecond
	mux := http.NewServeMux()
	mux.HandleFunc("/app/entry.js", func(w http.ResponseWriter, r *http.Request) {
		var src strings.Builder
		for i := 0; i < leaves; i++ {
			src.WriteString(`import "./leaf` + string(rune('0'+i)) + `.js";`)
		}
		src.WriteString(`document.body.setAttribute("data-leaves", window.leaves);`)
		_, _ = w.Write([]byte(src.String()))
	})
	mux.HandleFunc("/app/", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(delay)
		_, _ = w.Write([]byte(`window.leaves = (window.leaves || 0) + 1;`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	root, err := dom.Parse(`<html><body><script type="module" src="entry.js"></script></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	Run(root, Options{PageURL: srv.URL + "/app/", Client: srv.Client(), Timeout: 10 * time.Second})
	elapsed := time.Since(start)
	if got := dom.Find(root, "body").Attr["data-leaves"]; got != "6" {
		t.Fatalf("data-leaves = %q, want 6", got)
	}
	if elapsed > leaves*delay*2/3 {
		t.Errorf("six modules of %v each took %v: they were fetched one at a time", delay, elapsed)
	}
}
