// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package jsvm

import (
	"context"

	"github.com/hajimehoshi/ekuma"
)

// PromiseState is the state of a promise.
type PromiseState int

// The states of a promise.
const (
	PromiseStatePending PromiseState = iota
	PromiseStateFulfilled
	PromiseStateRejected
)

// Promise is a promise object.
type Promise struct{ o *Object }

func (r *Runtime) promiseOf(o *Object) *Promise {
	if o.promise == nil {
		o.promise = &Promise{o}
	}
	return o.promise
}

func (p *Promise) state() (ekuma.PromiseState, ekuma.Value) {
	if p.o.r.stopped.Load() || !p.o.v.IsPromise() {
		return ekuma.PromisePending, ekuma.Undefined
	}
	return p.o.v.PromiseState()
}

// State returns the promise's state. In a stopped runtime every promise
// is pending.
func (p *Promise) State() PromiseState {
	switch st, _ := p.state(); st {
	case ekuma.PromiseFulfilled:
		return PromiseStateFulfilled
	case ekuma.PromiseRejected:
		return PromiseStateRejected
	}
	return PromiseStatePending
}

// Result returns the value a promise was fulfilled with or the reason it
// was rejected with, and Undefined for one that is pending.
func (p *Promise) Result() Value {
	st, v := p.state()
	if st == ekuma.PromisePending {
		return _undefined
	}
	return p.o.r.fromJS(v)
}

// NewPromise returns a new promise, and the functions that resolve it with
// ToValue of a value and reject it with ToValue of a reason. Either runs
// the promise's reactions before it returns, when it is not called from a
// host function.
func (r *Runtime) NewPromise() (promise *Promise, resolve, reject func(interface{}) error) {
	if !r.enter() {
		failed := func(interface{}) error { return r.interrupted() }
		return r.promiseOf(r.gone()), failed, failed
	}
	defer r.leave()
	v, resolver := r.vm.NewPromise()
	settle := func(f func(context.Context, any) error) func(interface{}) error {
		return func(x interface{}) error {
			if err := r.enterRun(); err != nil {
				return err
			}
			defer r.leave()
			return r.check(f(r.ctx, r.toJS(r.ToValue(x))))
		}
	}
	return r.promiseOf(r.object(v)), settle(resolver.Resolve), settle(resolver.Reject)
}

// OnUnhandledRejection sets the function that is told of each promise
// that was rejected and has no handler, once the call from Go during
// which it was rejected has run its reactions. A handler added later does
// not take the report back. f may run JavaScript. A nil f ends the
// reports.
func (r *Runtime) OnUnhandledRejection(f func(*Promise)) {
	r.unhandled = f
	if !r.enter() {
		return
	}
	defer r.leave()
	if f == nil {
		r.vm.SetUnhandledRejection(nil)
		return
	}
	r.vm.SetUnhandledRejection(func(_ context.Context, promise, _ ekuma.Value) {
		o := r.object(promise)
		if r.holding {
			r.held = append(r.held, o)
			return
		}
		r.report(o)
	})
}

// report tells of a rejection. It is called by ekuma: a panic of the
// function it calls must not cross ekuma.
func (r *Runtime) report(o *Object) {
	defer func() { _ = recover() }()
	if r.unhandled != nil {
		r.unhandled(r.promiseOf(o))
	}
}
