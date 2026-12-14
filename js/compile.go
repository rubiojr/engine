// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"github.com/dop251/goja"
	"github.com/dop251/goja/parser"
)

// newVM is a goja runtime that never loads a source map, as compileScript's
// programs don't: eval, new Function and RunString parse with the
// runtime's own options.
func newVM() *goja.Runtime {
	vm := goja.New()
	vm.SetParserOptions(parser.WithDisableSourceMaps)
	return vm
}

// compileScript compiles a script the way goja.Compile does, without the
// source map its "//# sourceMappingURL=" comment names. goja loads one by
// default, and reads a URL with no scheme or a file scheme from the local
// file system: a page could have any file opened that way, and hang the
// load on one that blocks, such as a named pipe. Nothing here uses the
// maps: they only translate the positions in error messages.
func compileScript(name, src string) (*goja.Program, error) {
	ast, err := goja.Parse(name, src, parser.WithDisableSourceMaps)
	if err != nil {
		return nil, err
	}
	return goja.CompileAST(ast, false)
}
