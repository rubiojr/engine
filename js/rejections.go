// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import "github.com/go-webengine/engine/internal/jsvm"

// Unhandled promise rejections (HTML Standard, "Unhandled promise
// rejections").
//
// Most of what a page does after its first script is asynchronous, and what
// goes wrong there ends in a promise that is rejected with nobody listening.
// A browser says so: it fires "unhandledrejection" on the window and prints
// the reason. Without that, a page that stopped half way through its start
// gave no sign of why, and a page's own error reporting, which listens for
// the event, heard nothing.
//
// A rejection counts as unhandled when the task it happened in has ended, and
// the promise jobs with it, and still no handler was attached. A task here
// is a call into script that the engine makes from outside any other: a
// script, a timer's callback, an event it dispatches.

// maxRejectionsLogged bounds the lines logged for unhandled rejections over a
// render. The event is fired for every one of them all the same.
const maxRejectionsLogged = 50

// trackRejections has the VM tell the binder of every promise that was
// rejected and still has no handler when the call that rejected it has run
// its promise jobs.
func (b *binder) trackRejections() {
	b.vm.OnUnhandledRejection(func(p *jsvm.Promise) {
		b.unhandled = append(b.unhandled, p)
	})
}

// beginTask marks the start of a call into script from the engine. The
// function it returns marks the end of that call, and reports the rejections
// nobody handled if the call was not made from inside another.
func (b *binder) beginTask() func() {
	b.depth++
	return func() {
		b.depth--
		if b.depth == 0 {
			b.reportRejections()
		}
	}
}

// reportRejections fires "unhandledrejection" on the window for each promise
// that is still rejected with no handler, and logs its reason unless a
// listener cancelled the event.
func (b *binder) reportRejections() {
	if len(b.unhandled) == 0 || b.reporting {
		return
	}
	b.reporting = true
	defer func() { b.reporting = false }()
	pending := b.unhandled
	b.unhandled = nil
	for _, p := range pending {
		if b.expired() {
			return
		}
		reason := p.Result()
		if reason == nil {
			reason = jsvm.Undefined()
		}
		ev := b.newEvent("unhandledrejection")
		ev.Set("cancelable", true)
		ev.Set("promise", b.vm.ToValue(p))
		ev.Set("reason", reason)
		b.dispatch(b.windowNode, "unhandledrejection", ev)
		if prevented := ev.Get("defaultPrevented"); prevented != nil && prevented.ToBoolean() {
			continue
		}
		switch b.rejectionsLogged++; {
		case b.rejectionsLogged <= maxRejectionsLogged:
			b.logf("unhandled rejection: %s", describeThrown(reason))
		case b.rejectionsLogged == maxRejectionsLogged+1:
			b.logf("more unhandled rejections, which are not logged")
		}
	}
}
