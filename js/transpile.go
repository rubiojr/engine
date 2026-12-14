// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"strings"

	"github.com/evanw/esbuild/pkg/api"
)

// Classic scripts that goja cannot compile.
//
// goja's parser stops at syntax it does not have. The case that matters
// most is import(): a classic script may use it, unlike the import and
// export declarations of a module, and webpack's and Turbopack's runtimes,
// shipped as plain <script src>, load their chunks with it (confirmed on
// github.com's Support app, engine#412/#413), often with a specifier that is
// only known once the script runs, such as `await import(route.module)`.
//
// transpileModernJS re-emits such a script as ES2017 with esbuild. Every
// import() becomes a require() behind a promise, whatever its specifier,
// and the require is the module loader's (modules.go): the module is
// fetched, rewritten and evaluated when the import runs, and it is the same
// module a module script would get at that address. Other syntax newer than
// goja has, such as async generators, is lowered on the way.
//
// It is tried only for a script whose compile already failed, so a script
// goja can parse, which is nearly all of them, never comes here.

// requireGlobalName is the global through which a re-emitted script is
// handed its require(): the script takes it as a parameter, so that no
// script ever sees a global called require.
const requireGlobalName = "__webengineRequire"

// transpileModernJS re-emits src, whose compile failed, as ES2017. name is
// the script's address, or "inline#N" for an inline script, whose imports
// resolve against the page's address as an inline module's do.
func (b *binder) transpileModernJS(src, name string) (string, bool) {
	if b.opt.Client == nil {
		return "", false
	}
	scriptURL := name
	if !strings.HasPrefix(scriptURL, "http") {
		scriptURL = b.opt.PageURL
	}
	res := api.Transform(src, api.TransformOptions{
		Loader:        api.LoaderJS,
		Format:        api.FormatCommonJS,
		Target:        api.ES2017,
		Sourcefile:    scriptURL,
		LogLevel:      api.LogLevelSilent,
		Sourcemap:     api.SourceMapNone,
		LegalComments: api.LegalCommentsNone,
		Supported:     map[string]bool{"dynamic-import": false},
	})
	if len(res.Errors) > 0 {
		return "", false
	}
	// The global is set anew for each script, right before it runs: scripts
	// run one at a time, and each takes its own require as its parameter.
	b.vm.Set(requireGlobalName, b.makeRequireFn(scriptURL))
	return "(function(require){\n" + string(res.Code) + "\n})(" + requireGlobalName + ");", true
}
