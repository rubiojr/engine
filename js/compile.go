// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"github.com/go-webengine/engine/internal/jsvm"
)

// newVM is a runtime without the VM's own SharedArrayBuffer and Atomics.
// The binding has its own (atomics.go), whose memory a worker and a
// WebAssembly module can share, and it gives them to a cross-origin
// isolated page only.
func newVM() *jsvm.Runtime {
	vm := jsvm.New()
	g := vm.GlobalObject()
	_ = g.Delete("SharedArrayBuffer")
	_ = g.Delete("Atomics")
	return vm
}

// compileScript compiles a classic script. The VM reads no source map: a
// "//# sourceMappingURL=" comment is a comment.
func compileScript(name, src string) (*jsvm.Program, error) {
	return jsvm.Compile(name, src)
}
