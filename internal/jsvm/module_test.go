// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package jsvm

import (
	"errors"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

const base = "https://example.test/app/"

// moduleSite is a ModuleHost over a map of addresses to module text.
type moduleSite struct {
	files map[string]string
	loads []string
}

func (s *moduleSite) host() ModuleHost {
	return ModuleHost{
		Resolve: func(referrer, spec string) (string, bool) {
			if !strings.HasPrefix(spec, ".") && !strings.HasPrefix(spec, "/") && !strings.Contains(spec, ":") {
				return "", false
			}
			ref, err := url.Parse(referrer)
			if err != nil || !ref.IsAbs() {
				ref, _ = url.Parse(base)
			}
			u, err := ref.Parse(spec)
			if err != nil {
				return "", false
			}
			return u.String(), true
		},
		Load: func(address string) (string, error) {
			s.loads = append(s.loads, strings.TrimPrefix(address, base))
			if address == base+"panics.js" {
				panic("a panic of the host's")
			}
			src, ok := s.files[strings.TrimPrefix(address, base)]
			if !ok {
				return "", errors.New("HTTP 404")
			}
			return src, nil
		},
	}
}

func newModuleRuntime(files map[string]string) (*Runtime, *moduleSite) {
	r := New()
	site := &moduleSite{files: files}
	r.SetModuleHost(site.host())
	return r, site
}

func TestModules(t *testing.T) {
	r, site := newModuleRuntime(map[string]string{
		"entry.js": `import { name } from "./lib/a.js"; import b, { shared as viaB } from "./lib/b.js"; import data from "./data.json" with { type: "json" };
			import { shared } from "./lib/shared.js";
			globalThis.result = [name, b, data.answer, shared === viaB, import.meta.url].join("|");`,
		"lib/a.js":      `export { name } from "./shared.js";`,
		"lib/b.js":      `export * from "./shared.js"; export default "b";`,
		"lib/shared.js": `globalThis.sharedRuns = (globalThis.sharedRuns || 0) + 1; export const name = "shared"; export const shared = {};`,
		"data.json":     `{"answer": 42}`,
		"cycle-a.js":    `import { b } from "./cycle-b.js"; export function a() { return "a"; } globalThis.cycle = b();`,
		"cycle-b.js":    `import { a } from "./cycle-a.js"; export function b() { return "b sees " + a(); }`,
	})
	if err := r.ImportModule(base + "entry.js"); err != nil {
		t.Fatal(err)
	}
	if got, want := r.Get("result").String(), "shared|b|42|true|"+base+"entry.js"; got != want {
		t.Errorf("result = %s, want %s", got, want)
	}
	if r.Get("sharedRuns").ToInteger() != 1 {
		t.Errorf("a module imported three times ran %v times", r.Get("sharedRuns"))
	}
	// Importing it again loads and runs nothing.
	loaded := len(site.loads)
	if err := r.ImportModule(base + "entry.js"); err != nil || len(site.loads) != loaded {
		t.Errorf("a second import: %v, loads %v", err, site.loads[loaded:])
	}
	if err := r.ImportModule(base + "cycle-a.js"); err != nil || r.Get("cycle").String() != "b sees a" {
		t.Errorf("a cycle: %v, %v", r.Get("cycle"), err)
	}
}

func TestDynamicImport(t *testing.T) {
	r, site := newModuleRuntime(map[string]string{
		"lib/chunk.js": `export const value = "chunk of " + import.meta.url;`,
		"chunk.js":     `export const value = "the page's chunk";`,
	})
	// A classic script imports from its own address.
	if _, err := r.RunScript(base+"lib/runtime.js", `import("./chunk.js").then(function (m) { globalThis.fromScript = m.value; });`); err != nil {
		t.Fatal(err)
	}
	if got, want := r.Get("fromScript").String(), "chunk of "+base+"lib/chunk.js"; got != want {
		t.Errorf("fromScript = %q, want %q", got, want)
	}
	// One without an address imports as the host says: here, as the page.
	run(t, r, `var name = "./chunk.js"; import(name).then(function (m) { globalThis.fromEval = m.value; });`)
	if got := r.Get("fromEval").String(); got != "the page's chunk" {
		t.Errorf("fromEval = %q", got)
	}
	// What cannot be had rejects with a TypeError.
	run(t, r, `var outcomes = {};
		for (const spec of ["./missing.js", "bare", "./panics.js"]) import(spec).catch(function (e) { outcomes[spec] = e instanceof TypeError ? "TypeError" : String(e); });`)
	want := map[string]interface{}{"./missing.js": "TypeError", "bare": "TypeError", "./panics.js": "Error: a panic of the host's"}
	if got := r.Get("outcomes").Export(); !reflect.DeepEqual(got, want) {
		t.Errorf("outcomes = %v, want %v", got, want)
	}
	if r.Stopped() {
		t.Error("a host that panics stopped the runtime")
	}
	if !reflect.DeepEqual(site.loads, []string{"lib/chunk.js", "chunk.js", "missing.js", "panics.js"}) {
		t.Errorf("loads = %v", site.loads)
	}
	// A runtime without a host has no modules to import.
	bare := New()
	run(t, bare, `import("./x.js").catch(function (e) { globalThis.outcome = e instanceof TypeError; });`)
	if v := bare.Get("outcome"); v == nil || !v.ToBoolean() {
		t.Errorf("import() without a host: outcome = %v", v)
	}
	if err := bare.ImportModule(base + "x.js"); err == nil {
		t.Error("ImportModule without a host did not fail")
	}
}

func TestModuleErrors(t *testing.T) {
	r, _ := newModuleRuntime(map[string]string{
		"throws.js":        `globalThis.ranThrows = true; throw new RangeError("boom");`,
		"syntax.js":        `this is not a module {{{`,
		"bad-dep.js":       `import "./syntax.js"; globalThis.ranBadDep = true;`,
		"gone-dep.js":      `import "./missing.js"; globalThis.ranGoneDep = true;`,
		"bare-dep.js":      `import "no-such-package";`,
		"imports-throw.js": `import "./throws.js"; globalThis.ranAfterThrow = true;`,
	})
	var reported []string
	r.OnUnhandledRejection(func(p *Promise) { reported = append(reported, p.Result().String()) })

	var ex *Exception
	var syntax *CompilerSyntaxError
	err := r.ImportModule(base + "throws.js")
	if !errors.As(err, &ex) || ex.Value().(*Object).Get("message").String() != "boom" || !strings.Contains(err.Error(), "RangeError: boom") {
		t.Errorf("a module that throws: err = %v", err)
	}
	// It is the same error the next time, and the module does not run again.
	r.Set("ranThrows", false)
	if err := r.ImportModule(base + "throws.js"); !errors.As(err, &ex) || r.Get("ranThrows").ToBoolean() {
		t.Errorf("importing it again: err = %v, ran = %v", err, r.Get("ranThrows"))
	}
	if err := r.ImportModule(base + "imports-throw.js"); !errors.As(err, &ex) || r.Get("ranAfterThrow") != nil {
		t.Errorf("a module that imports one that throws: err = %v", err)
	}
	if err := r.ImportModule(base + "syntax.js"); !errors.As(err, &syntax) || !strings.Contains(err.Error(), "syntax.js") {
		t.Errorf("a module that does not parse: err = %v", err)
	}
	if err := r.ImportModule(base + "missing.js"); err == nil || errors.As(err, &ex) || err.Error() != "HTTP 404" {
		t.Errorf("a module that is not there: err = %v, want the host's own", err)
	}
	for name, want := range map[string]string{"bad-dep.js": "SyntaxError", "gone-dep.js": "TypeError", "bare-dep.js": "TypeError"} {
		err := r.ImportModule(base + name)
		if !errors.As(err, &ex) || ex.Value().(*Object).Get("name").String() != want {
			t.Errorf("%s: err = %v, want a %s", name, err, want)
		}
	}
	if r.Get("ranBadDep") != nil || r.Get("ranGoneDep") != nil {
		t.Error("a module ran though one it imports could not be had")
	}
	if err := r.RunModule(base, `syntax error here {{{`); !errors.As(err, &syntax) {
		t.Errorf("RunModule of text that does not parse: err = %v", err)
	}
	if err := r.RunModule(base, `throw new Error("inline boom");`); !errors.As(err, &ex) {
		t.Errorf("RunModule of a module that throws: err = %v", err)
	}
	// The error of evaluating a module is returned, not reported as well.
	if reported != nil {
		t.Errorf("reported as unhandled: %q", reported)
	}
	// A rejection the module only causes is reported.
	if err := r.RunModule(base, `Promise.reject("stray"); throw new Error("and throws");`); !errors.As(err, &ex) {
		t.Errorf("err = %v", err)
	}
	if !reflect.DeepEqual(reported, []string{"stray"}) {
		t.Errorf("reported %q, want the stray rejection alone", reported)
	}
}

func TestTopLevelAwait(t *testing.T) {
	r, _ := newModuleRuntime(map[string]string{
		"waits.js": `export const value = await new Promise(function (resolve) { globalThis.release = resolve; }); globalThis.after = "after " + value;`,
		"entry.js": `import { value } from "./waits.js"; globalThis.entry = "entry got " + value;`,
		"fails.js": `await new Promise(function (_, reject) { globalThis.fail = reject; }); globalThis.never = true;`,
	})
	var reported []string
	r.OnUnhandledRejection(func(p *Promise) { reported = append(reported, p.Result().String()) })
	// A module that waits has not failed.
	if err := r.ImportModule(base + "entry.js"); err != nil {
		t.Fatal(err)
	}
	if r.Get("after") != nil || r.Get("entry") != nil {
		t.Fatal("the modules went past the await")
	}
	run(t, r, `release("released")`)
	if got := r.Get("after").String() + ", " + r.Get("entry").String(); got != "after released, entry got released" {
		t.Errorf("after the release: %s", got)
	}
	if err := r.RunModule(base, `const x = await Promise.resolve(5); globalThis.inline = x * 2;`); err != nil || r.Get("inline").ToInteger() != 10 {
		t.Errorf("an inline module that awaits: %v, %v", r.Get("inline"), err)
	}
	// One that fails after it waited is an unhandled rejection.
	if err := r.ImportModule(base + "fails.js"); err != nil {
		t.Fatal(err)
	}
	run(t, r, `fail("failed late")`)
	if !reflect.DeepEqual(reported, []string{"failed late"}) || r.Get("never") != nil {
		t.Errorf("reported %q", reported)
	}
}
