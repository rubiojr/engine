// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-webengine/engine/internal/jsvm"

	"github.com/go-webengine/engine/dom"
)

// ES modules.
//
// The VM links and evaluates modules itself. This file is the host side of
// that: where a specifier leads, by the page's import map, and the text of
// the module at an address, fetched once. import declarations, import() in
// a module or a classic script and import.meta.url all go through it.
//
// A module is fetched when the VM asks for it, which for a static graph is
// one module at a time. So the graph is fetched ahead, in parallel, before
// its first module is evaluated.

const (
	// maxModuleFetches and maxModuleSourceBytes bound what the modules of
	// one page may fetch, however they come to be imported.
	maxModuleFetches     = 1200
	maxModuleSourceBytes = 48 << 20
	// modulePrefetchTimeout bounds fetching a graph ahead. What is not
	// fetched by then is fetched when it is imported, or not at all once
	// the script budget is spent.
	modulePrefetchTimeout = 20 * time.Second
	// moduleFetchTimeout bounds one fetch, and moduleFetchRetries is how
	// often a fetch that failed for now (a 429, a 5xx, a broken
	// connection) is tried again: a graph fetched in parallel can draw a
	// rate limit from its origin.
	moduleFetchTimeout = 8 * time.Second
	moduleFetchRetries = 2
	// modulePrefetchWorkers is how many modules are fetched at a time.
	modulePrefetchWorkers = 8
)

// moduleSource is a module as it was fetched. It is made once, by whoever
// asks first: the fetch ahead or the import itself.
type moduleSource struct {
	once sync.Once
	// code is the module's text.
	code string
	// imports are the specifiers of the module's static imports, as far as
	// a look at its text can tell: they say what to fetch ahead, no more.
	imports []string
	err     error
}

// moduleSources are the sources of a page's modules by address, and what
// fetching them has cost. It is the only part of the loader that is used
// from more than one goroutine.
type moduleSources struct {
	mu      sync.Mutex
	byURL   map[string]*moduleSource
	fetched int
	bytes   int
}

// documentImportMap is the page's import map, read when the first module
// specifier is resolved: a map has to come before the modules it is for.
func (b *binder) documentImportMap() *importMap {
	if !b.importMapRead {
		b.importMapRead = true
		if b.root != nil {
			b.importMap = parseImportMaps(b.root, b.opt.PageURL)
		}
	}
	return b.importMap
}

// resolveModule is the address of the module that spec names in the module
// or script at importer.
func (b *binder) resolveModule(importer, spec string) (string, bool) {
	return b.documentImportMap().resolveModuleSpecifier(importer, spec)
}

// errScriptBudget is what importing a module fails with once the script
// budget is spent.
var errScriptBudget = errors.New("script budget exceeded")

// installModuleLoader gives the VM this page's modules.
func (b *binder) installModuleLoader() {
	b.vm.SetModuleHost(jsvm.ModuleHost{
		Resolve: func(referrer, spec string) (string, bool) {
			// A script that has no address of its own, an inline one or one
			// a host evaluates, imports as the page does.
			if !strings.HasPrefix(referrer, "http://") && !strings.HasPrefix(referrer, "https://") {
				referrer = b.opt.PageURL
			}
			return b.resolveModule(referrer, spec)
		},
		Load: func(abs string) (string, error) {
			if b.expired() {
				return "", errScriptBudget
			}
			src := b.moduleSource(b.opt.Ctx, abs)
			return src.code, src.err
		},
	})
}

// importModule evaluates the module at abs and what it imports, if this is
// its first import. A module that waits at a top-level await has not failed.
func (b *binder) importModule(abs string) error {
	if b.expired() {
		return errScriptBudget
	}
	return b.vm.ImportModule(abs)
}

// moduleSource fetches the module at abs, once. It is safe to
// call from several goroutines.
func (b *binder) moduleSource(ctx context.Context, abs string) *moduleSource {
	s := &b.moduleSources
	s.mu.Lock()
	src := s.byURL[abs]
	if src == nil {
		src = &moduleSource{}
		if s.byURL == nil {
			s.byURL = map[string]*moduleSource{}
		}
		s.byURL[abs] = src
	}
	s.mu.Unlock()
	src.once.Do(func() {
		text, err := b.fetchModule(ctx, abs)
		if err != nil {
			src.err = fmt.Errorf("fetching %s: %w", abs, err)
			return
		}
		src.imports = staticImports(text)
		src.code = text
	})
	return src
}

// staticImportRe finds the specifiers of import and export declarations.
// It reads text, not syntax, so it can be wrong either way: what it finds
// is only fetched ahead of time, and a module is imported by its code.
var staticImportRe = regexp.MustCompile(
	`(?:^|[;}\s/])(?:import|export)\b[^;'"()]*?\bfrom\s*["']([^"'\n]+)["']` +
		`|(?:^|[;}\s/])import\s*["']([^"'\n]+)["']`)

func staticImports(src string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range staticImportRe.FindAllStringSubmatch(src, -1) {
		spec := m[1]
		if spec == "" {
			spec = m[2]
		}
		if !seen[spec] {
			seen[spec] = true
			out = append(out, spec)
		}
	}
	return out
}

// prefetchModules fetches the modules at roots and everything
// they import statically, several at a time, so that evaluating them finds
// their sources ready. It gives up when its time is spent; nothing depends
// on it but speed.
func (b *binder) prefetchModules(roots []string) {
	if b.opt.Client == nil || len(roots) == 0 {
		return
	}
	b.documentImportMap() // read here: the goroutines below only look at it
	ctx, cancel := context.WithDeadline(b.opt.Ctx, b.deadman)
	defer cancel()
	ctx, cancelStage := context.WithTimeout(ctx, modulePrefetchTimeout)
	defer cancelStage()

	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		seen = map[string]bool{}
		slot = make(chan struct{}, modulePrefetchWorkers)
	)
	var visit func(abs string)
	visit = func(abs string) {
		mu.Lock()
		if seen[abs] || len(seen) >= maxModuleFetches {
			mu.Unlock()
			return
		}
		seen[abs] = true
		mu.Unlock()
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case slot <- struct{}{}:
			case <-ctx.Done():
				return
			}
			src := b.moduleSource(ctx, abs)
			<-slot
			for _, spec := range src.imports {
				if dep, ok := b.importMap.resolveModuleSpecifier(abs, spec); ok {
					visit(dep)
				}
			}
		}()
	}
	for _, root := range roots {
		visit(root)
	}
	wg.Wait()
}

// fetchModule gets a module's source, within what the page's modules may
// fetch in all.
func (b *binder) fetchModule(ctx context.Context, abs string) (string, error) {
	if b.opt.Client == nil {
		return "", errors.New("no HTTP client")
	}
	if !strings.HasPrefix(abs, "http://") && !strings.HasPrefix(abs, "https://") {
		return "", errors.New("not an http or https address")
	}
	s := &b.moduleSources
	s.mu.Lock()
	spent := s.fetched >= maxModuleFetches || s.bytes >= maxModuleSourceBytes
	if !spent {
		s.fetched++
	}
	s.mu.Unlock()
	if spent {
		return "", errors.New("the page's modules have fetched all they may")
	}
	for attempt := 0; ; attempt++ {
		body, retry, after, err := b.fetchModuleOnce(ctx, abs)
		if err == nil {
			s.mu.Lock()
			s.bytes += len(body)
			s.mu.Unlock()
			return body, nil
		}
		if !retry || attempt >= moduleFetchRetries || ctx.Err() != nil {
			return "", err
		}
		// An origin that limits the rate says how long to wait; asking again
		// sooner only draws another 429.
		if after == 0 {
			after = time.Duration(attempt+1) * 150 * time.Millisecond
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(after):
		}
	}
}

// fetchModuleOnce is one attempt at a module's source. retry says that the
// failure may pass, and after how long the origin asked to be left alone.
func (b *binder) fetchModuleOnce(ctx context.Context, abs string) (body string, retry bool, after time.Duration, err error) {
	rctx, cancel := context.WithTimeout(ctx, moduleFetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(rctx, http.MethodGet, abs, nil)
	if err != nil {
		return "", false, 0, err
	}
	if b.opt.UserAgent != "" {
		req.Header.Set("User-Agent", b.opt.UserAgent)
	}
	resp, err := b.opt.Client.Do(req)
	if err != nil {
		return "", true, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		retry = resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		if resp.StatusCode == http.StatusTooManyRequests {
			after = retryAfter(resp.Header.Get("Retry-After"))
		}
		return "", retry, after, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxModuleSourceBytes+1))
	if err != nil {
		return "", true, 0, err
	}
	if len(raw) > maxModuleSourceBytes {
		return "", false, 0, errors.New("module too large")
	}
	return string(raw), false, 0, nil
}

// maxRetryAfter is the longest a Retry-After is honoured for: a module is
// not worth more of the script budget than that.
const maxRetryAfter = 5 * time.Second

// retryAfter reads a Retry-After header: a number of seconds or an HTTP
// date. It is 0 for neither, and never more than maxRetryAfter.
func retryAfter(v string) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	var wait time.Duration
	if secs, err := strconv.Atoi(v); err == nil {
		wait = time.Duration(secs) * time.Second
	} else if at, err := http.ParseTime(v); err == nil {
		wait = time.Until(at)
	}
	if wait < 0 {
		return 0
	}
	return min(wait, maxRetryAfter)
}

// moduleScript is a <script type="module"> element.
type moduleScript struct {
	node *dom.Node
	// src is the address its src attribute names, for an external one.
	src string
	// inline is the text of an inline one, and name what its errors call it.
	inline, name string
}

// collectModuleScripts returns the document's module scripts in order.
func (b *binder) collectModuleScripts() []moduleScript {
	var out []moduleScript
	i := 0
	var walk func(n *dom.Node)
	walk = func(n *dom.Node) {
		if n.Type == dom.Element && n.Tag == "script" && scriptIsModule(n) {
			i++
			if src, ok := n.Attribute("src"); ok && strings.TrimSpace(src) != "" {
				out = append(out, moduleScript{node: n, src: strings.TrimSpace(src)})
			} else if text := scriptText(n); strings.TrimSpace(text) != "" {
				out = append(out, moduleScript{node: n, inline: text, name: "inline-module#" + strconv.Itoa(i)})
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(b.root)
	return out
}

// scriptIsModule reports whether a <script> is a module script.
func scriptIsModule(n *dom.Node) bool {
	t, ok := n.Attribute("type")
	return ok && strings.EqualFold(strings.TrimSpace(t), "module")
}

// runModuleScripts evaluates the module scripts that have not run yet, in
// document order: they are deferred, so this comes after the classic
// scripts. A module script runs once in a session, as a classic one does.
func (b *binder) runModuleScripts(res *Result) {
	var pending []moduleScript
	for _, s := range b.collectModuleScripts() {
		if !b.executed[s.node] {
			pending = append(pending, s)
		}
	}
	if len(pending) == 0 {
		return
	}

	// Fetch what the scripts import ahead of running any of them.
	var roots []string
	for i := range pending {
		s := &pending[i]
		if s.src != "" {
			if abs, ok := resolveURL(b.opt.PageURL, s.src); ok {
				s.src = abs
				roots = append(roots, abs)
			}
			continue
		}
		for _, spec := range staticImports(s.inline) {
			if abs, ok := b.resolveModule(b.opt.PageURL, spec); ok {
				roots = append(roots, abs)
			}
		}
	}
	b.prefetchModules(roots)

	for _, s := range pending {
		if res.ScriptsRun+res.ScriptsFailed >= maxScripts {
			if !b.scriptsCapWarned {
				b.scriptsCapWarned = true
				b.logf("script cap reached (%d): remaining <script> elements this render will not run", maxScripts)
			}
			return
		}
		if b.expired() {
			return
		}
		b.executed[s.node] = true
		name := s.src
		if s.src == "" {
			name = s.name
		}
		err := b.runModuleScript(s)
		if s.src != "" {
			var syntax *jsvm.CompilerSyntaxError
			if src := b.moduleSources.get(s.src); err != nil && (src != nil && src.err != nil || errors.As(err, &syntax)) {
				// The module, or its text, could not be had: the element
				// hears of it, as when a classic script cannot be fetched.
				b.logf("module %s: %v", name, err)
				b.dispatch(s.node, "error", b.newEvent("error"))
				res.ScriptsFailed++
				continue
			}
		}
		if err != nil {
			b.logf("module %s: %s", name, describeError(err))
			res.ScriptsFailed++
		} else {
			res.ScriptsRun++
		}
		b.dispatch(s.node, "load", b.newEvent("load"))
	}
}

// runModuleScript evaluates one module script, as a task of its own. A
// panic in a binding it reaches ends that script only.
func (b *binder) runModuleScript(s moduleScript) (err error) {
	defer b.beginTask()()
	defer func() {
		if r := recover(); r != nil {
			err = panicError(r)
		}
	}()
	if s.src == "" {
		return b.runInlineModule(s.inline)
	}
	return b.importModule(s.src)
}

// get returns what is known of the module at abs, or nil.
func (s *moduleSources) get(abs string) *moduleSource {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.byURL[abs]
}

// runInlineModule evaluates the text of an inline module script. Its
// address is the page's: that is what its imports resolve against.
func (b *binder) runInlineModule(text string) error {
	return b.vm.RunModule(b.opt.PageURL, text)
}

// hasPendingModuleScripts reports whether the document holds a module
// script that has not run.
func (b *binder) hasPendingModuleScripts() bool {
	for _, s := range b.collectModuleScripts() {
		if !b.executed[s.node] {
			return true
		}
	}
	return false
}
