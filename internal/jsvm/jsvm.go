// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

// Package jsvm is the JavaScript virtual machine the DOM binding is written
// against, over github.com/hajimehoshi/ekuma.
//
// ekuma's host API follows syscall/js: a Value is an opaque handle, and
// every operation on one takes a context and returns an error. The binding
// is some twenty thousand lines of host functions that read arguments,
// compare objects and define properties, so this package gives it values
// that Go can hold and compare:
//
//   - A primitive is a Go value. Reading a number or a string an argument
//     holds calls nothing.
//   - There is one *Object for each JavaScript object, so objects compare
//     with == and key a Go map.
//   - A host function is a func(FunctionCall) Value. What it panics with is
//     thrown in JavaScript: a Value, an *Exception, or an error.
//
// # Stopping a script
//
// Interrupt stops JavaScript from another goroutine. If nothing is running,
// the next script or function call fails with an *InterruptedError and the
// runtime goes on. If something is running, it is stopped, and the runtime
// with it: ekuma has no use for a VM after one of its calls was stopped.
// From then on Stopped reports true, calls into JavaScript fail with an
// *InterruptedError, and everything else does nothing and gives nil.
//
// A Runtime and its values belong to one goroutine at a time. Interrupt,
// ClearInterrupt and Stopped may be called from any.
package jsvm

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hajimehoshi/ekuma"
)

// Runtime is a JavaScript virtual machine and its global object.
type Runtime struct {
	vm     *ekuma.VM
	h      helpers
	global *Object

	// ctx is the context of every call into the VM. It is cancelled once,
	// by an Interrupt that finds the VM in a call.
	ctx    context.Context
	cancel context.CancelFunc

	mu      sync.Mutex // guards busy, pending and reason
	busy    bool       // a call from Go into the VM has not returned
	pending bool       // an Interrupt waits for the next script
	reason  interface{}
	stopped atomic.Bool

	// nest counts the calls into the VM that have not returned: one from
	// Go, and those host functions make while it runs.
	nest int
	// hostDepth counts the host functions that have not returned.
	hostDepth int
	// bufs are copies of the ArrayBuffers of JavaScript that host functions
	// asked for, to be written back when the function returns.
	bufs []pendingBuf

	symbols map[*Symbol]ekuma.Value

	unhandled func(*Promise)
	// held are the rejections reported while a module is evaluated, and
	// own those of the promises of evaluating a module, which are not
	// reported: they are the error of the evaluation.
	holding   bool
	held, own []*Object

	modules    map[string]*ekuma.Module
	moduleHost ModuleHost
}

// New returns a runtime with the standard built-in objects.
func New() *Runtime {
	r := &Runtime{vm: new(ekuma.VM), symbols: map[*Symbol]ekuma.Value{}}
	r.ctx, r.cancel = context.WithCancel(context.Background())
	r.h = newHelpers(r.ctx, r.vm)
	r.global = r.object(r.vm.Global())
	return r
}

// GlobalObject returns the global object.
func (r *Runtime) GlobalObject() *Object { return r.global }

// Get returns a property of the global object, or nil if it has none of
// that name.
func (r *Runtime) Get(name string) Value { return r.global.Get(name) }

// Set sets a property of the global object to ToValue(value).
func (r *Runtime) Set(name string, value interface{}) error { return r.global.Set(name, value) }

// SetTimeSource sets the clock that Date reads.
func (r *Runtime) SetTimeSource(now func() time.Time) {
	if !r.stopped.Load() {
		r.vm.SetClock(now)
	}
}

// Stopped reports whether a script was stopped while it ran. A stopped
// runtime runs no more JavaScript.
func (r *Runtime) Stopped() bool { return r.stopped.Load() }

// Interrupt stops the JavaScript that runs, and the runtime with it. If
// none runs, the next script or function call fails instead, with an
// *InterruptedError whose value is v, unless ClearInterrupt comes first.
func (r *Runtime) Interrupt(v interface{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reason = v
	if r.busy {
		// The call may be about to return without having seen the context,
		// and ekuma takes no call with a context that is done.
		r.stopped.Store(true)
		r.cancel()
		return
	}
	r.pending = true
}

// ClearInterrupt takes back an Interrupt that has stopped nothing yet.
func (r *Runtime) ClearInterrupt() {
	r.mu.Lock()
	r.pending = false
	r.mu.Unlock()
}

func (r *Runtime) interrupted() *InterruptedError {
	r.mu.Lock()
	defer r.mu.Unlock()
	return &InterruptedError{r.reason}
}

// enter begins a call into the VM, which leave ends. It reports false for a
// stopped runtime: the caller gives its zero result.
func (r *Runtime) enter() bool {
	if r.stopped.Load() {
		return false
	}
	if r.nest == 0 {
		r.mu.Lock()
		r.busy = true
		r.mu.Unlock()
	}
	r.nest++
	return true
}

func (r *Runtime) leave() {
	r.nest--
	if r.nest == 0 {
		r.mu.Lock()
		r.busy = false
		r.mu.Unlock()
	}
}

// enterRun is enter for a call that runs a script or a function. An
// interrupt that waited for one ends it before it starts.
func (r *Runtime) enterRun() error {
	if r.stopped.Load() {
		return r.interrupted()
	}
	if r.nest == 0 {
		r.mu.Lock()
		if r.pending {
			r.pending = false
			err := &InterruptedError{r.reason}
			r.mu.Unlock()
			return err
		}
		r.busy = true
		r.mu.Unlock()
	}
	r.nest++
	return nil
}

// check turns an error of ekuma into one of this package.
func (r *Runtime) check(err error) error {
	if err == nil {
		return nil
	}
	var se *ekuma.ScriptError
	if errors.As(err, &se) {
		return &Exception{val: r.fromJS(se.Value), msg: se.Error()}
	}
	var sy *ekuma.SyntaxError
	if errors.As(err, &sy) {
		return &CompilerSyntaxError{err}
	}
	// The context stopped the call, or ekuma failed: either way the VM
	// takes no more calls.
	r.stopped.Store(true)
	var ie *ekuma.InternalError
	if errors.As(err, &ie) {
		return err
	}
	return r.interrupted()
}

// must panics with the exception err is, as the methods without an error
// result do when JavaScript throws. It reports whether err is nil.
func (r *Runtime) must(err error) bool {
	err = r.check(err)
	if err == nil {
		return true
	}
	if ex, ok := err.(*Exception); ok {
		panic(ex)
	}
	return false
}

// Program is a parsed script, which any runtime can run.
type Program struct{ u *ekuma.UnboundScript }

// Compile parses a classic script. name is its address: stack traces show
// it, and the script's import() calls resolve against it.
func Compile(name, src string) (*Program, error) {
	u, err := ekuma.ParseUnboundScript(context.Background(), name, src)
	if err != nil {
		return nil, &CompilerSyntaxError{err}
	}
	return &Program{u}, nil
}

// RunProgram runs a script and returns the value of its last statement.
func (r *Runtime) RunProgram(p *Program) (Value, error) {
	if err := r.enterRun(); err != nil {
		return nil, err
	}
	defer r.leave()
	v, err := r.vm.BindScript(p.u).Evaluate(r.ctx)
	if err = r.check(err); err != nil {
		return nil, err
	}
	return r.fromJS(v), nil
}

// RunScript compiles and runs a script.
func (r *Runtime) RunScript(name, src string) (Value, error) {
	p, err := Compile(name, src)
	if err != nil {
		return nil, err
	}
	return r.RunProgram(p)
}

// RunString runs a script that has no address.
func (r *Runtime) RunString(src string) (Value, error) { return r.RunScript("<eval>", src) }
