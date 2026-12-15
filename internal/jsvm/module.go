// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package jsvm

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/hajimehoshi/ekuma"
)

// ModuleHost is how a runtime finds the modules its code imports, with an
// import declaration or with import(), in a module or in a classic
// script.
type ModuleHost struct {
	// Resolve returns the address of the module that specifier names in
	// the script or module whose address is referrer, and whether it names
	// one.
	Resolve func(referrer, specifier string) (string, bool)
	// Load returns the source text of the module at an address.
	Load func(address string) (string, error)
}

// SetModuleHost sets where the runtime's modules come from. A module is
// loaded once: every import of its address gets the same module.
// import.meta.url is a module's address.
func (r *Runtime) SetModuleHost(h ModuleHost) {
	if !r.enter() {
		return
	}
	defer r.leave()
	r.modules = map[string]*ekuma.Module{}
	r.moduleHost = h
	r.vm.SetModuleLoader(func(ctx context.Context, req ekuma.ModuleRequest) (m *ekuma.Module, err error) {
		// A panic of the host's must not cross ekuma.
		defer func() {
			if p := recover(); p != nil {
				m, err = nil, r.thrown(p)
			}
		}()
		address, ok := h.Resolve(req.ReferrerName, req.Specifier)
		if !ok {
			return nil, r.typeError(fmt.Sprintf("Failed to resolve module specifier %q", req.Specifier))
		}
		m, err = r.module(ctx, address, req.Attributes["type"] == "json")
		var syntax *ekuma.SyntaxError
		if err != nil && !errors.As(err, &syntax) {
			// A module that cannot be had is a TypeError, as in a browser.
			return nil, r.typeError(fmt.Sprintf("Failed to import %s: %v", address, err))
		}
		return m, err
	})
	r.vm.SetImportMeta(func(_ context.Context, m *ekuma.Module) map[string]any {
		return map[string]any{"url": m.Name()}
	})
}

// typeError is the error that makes ekuma throw a TypeError.
func (r *Runtime) typeError(msg string) error {
	v, err := r.h.typeError.Invoke(r.ctx, msg)
	if err != nil {
		return err
	}
	return &ekuma.ScriptError{Value: v}
}

// module returns the module at an address, loading it if this is the
// first time it is asked for.
func (r *Runtime) module(ctx context.Context, address string, json bool) (*ekuma.Module, error) {
	key := address
	if json {
		key = "json:" + address
	}
	if m := r.modules[key]; m != nil {
		return m, nil
	}
	if r.moduleHost.Load == nil {
		return nil, errors.New("no module host")
	}
	src, err := r.moduleHost.Load(address)
	if err != nil {
		return nil, err
	}
	var m *ekuma.Module
	if json {
		m, err = r.vm.ParseJSONModule(ctx, address, src)
	} else {
		m, err = r.vm.ParseModule(ctx, address, src)
	}
	if err != nil {
		return nil, err
	}
	r.modules[key] = m
	return m, nil
}

// ImportModule evaluates the module at an address and the modules it
// imports, those that have not been evaluated yet.
//
// The error is that of loading the module, a *CompilerSyntaxError if its
// text does not parse, or an *Exception: what it or a module it imports
// threw, or could not import. A module that waits at a top-level await
// has not failed: it goes on when what it waits for settles, and if it
// fails then, that is an unhandled rejection.
func (r *Runtime) ImportModule(address string) error {
	if err := r.enterRun(); err != nil {
		return err
	}
	defer r.leave()
	m, err := r.module(r.ctx, address, false)
	if err != nil {
		var syntax *ekuma.SyntaxError
		if errors.As(err, &syntax) {
			return &CompilerSyntaxError{err}
		}
		return err
	}
	return r.evaluate(m)
}

// RunModule evaluates src as a module of its own that no other can
// import. name is the address its imports resolve against. The error is
// as ImportModule's.
func (r *Runtime) RunModule(name, src string) error {
	if err := r.enterRun(); err != nil {
		return err
	}
	defer r.leave()
	m, err := r.vm.ParseModule(r.ctx, name, src)
	if err != nil {
		return r.check(err)
	}
	return r.evaluate(m)
}

func (r *Runtime) evaluate(m *ekuma.Module) error {
	// A module that throws rejects the promise of its evaluation, which
	// nothing handles: that is the error to return, not a rejection to
	// report as well.
	outer := !r.holding
	r.holding = true
	p, err := m.Evaluate(r.ctx)
	var held []*Object
	if outer {
		r.holding = false
		held, r.held = r.held, nil
	}
	err = r.check(err)
	if err == nil {
		if st, reason := p.PromiseState(); st == ekuma.PromiseRejected {
			r.own = append(r.own, r.object(p))
			err = &Exception{val: r.fromJS(reason), msg: (&ekuma.ScriptError{Value: reason}).Error()}
		}
	}
	if outer {
		own := r.own
		r.own = nil
		for _, o := range held {
			if !slices.Contains(own, o) {
				r.report(o)
			}
		}
	}
	return err
}
