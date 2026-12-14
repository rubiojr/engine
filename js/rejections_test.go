// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"fmt"
	"strings"
	"testing"
)

func TestUnhandledRejectionIsReported(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		window.addEventListener('unhandledrejection', function (e) {
			console.log('event=' + e.reason.message + ' promise=' + (e.promise instanceof Promise));
			if (e.reason.message === 'quiet') e.preventDefault();
		});
		Promise.reject(new Error('lost'));
		Promise.reject(new Error('quiet'));
		(async function () { await null; undefinedFunction(); })();
		setTimeout(function () { Promise.reject('from a timer'); }, 0);
	`))
	mustHave(t, logs,
		"event=lost promise=true",
		"engine: unhandled rejection: Error: lost",
		"event=quiet",
		"unhandled rejection: ReferenceError: undefinedFunction is not defined",
		"unhandled rejection: from a timer",
	)
	if has(logs, "unhandled rejection: Error: quiet") {
		t.Errorf("a rejection whose event was cancelled was logged:\n%s", strings.Join(logs, "\n"))
	}
}

func TestHandledRejectionIsNotReported(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		Promise.reject(new Error('caught')).catch(function () { console.log('caught'); });
		// The handler comes later in the same task, after an event was
		// dispatched from inside the script.
		var late = Promise.reject(new Error('late'));
		document.body.dispatchEvent(new Event('x'));
		late.catch(function () {});
		new Promise(function (_, reject) { setTimeout(function () { reject(new Error('async')); }, 0); })
			.then(function () {}, function () { console.log('async caught'); });
	`))
	mustHave(t, logs, "caught", "async caught")
	if has(logs, "unhandled rejection") {
		t.Errorf("a handled rejection was reported:\n%s", strings.Join(logs, "\n"))
	}
}

func TestUnhandledRejectionLogIsBounded(t *testing.T) {
	_, logs, _ := runJS(t, page(fmt.Sprintf(`
		var seen = 0;
		window.addEventListener('unhandledrejection', function () { seen++; });
		for (var i = 0; i < %d; i++) Promise.reject(i);
		setTimeout(function () { console.log('seen=' + seen); }, 0);
	`, maxRejectionsLogged+20)))
	n := 0
	for _, l := range logs {
		if strings.Contains(l, "unhandled rejection: ") {
			n++
		}
	}
	if n != maxRejectionsLogged {
		t.Errorf("%d rejections logged, want %d", n, maxRejectionsLogged)
	}
	mustHave(t, logs, "more unhandled rejections, which are not logged", fmt.Sprintf("seen=%d", maxRejectionsLogged+20))
}

func TestReportError(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		window.addEventListener('error', function (e) {
			console.log('event=' + e.error.message + ':' + (e.message.indexOf('Error: ' + e.error.message) === 0));
			if (e.error.message === 'quiet') e.preventDefault();
		});
		console.log('type=' + typeof reportError);
		reportError(new Error('loud'));
		reportError(new Error('quiet'));
		reportError('a string');
		console.log('after');
	`))
	mustHave(t, logs, "type=function", "event=loud:true", "engine: reported error: Error: loud", "event=quiet:true",
		"reported error: a string", "after")
	if has(logs, "reported error: Error: quiet") {
		t.Errorf("an error whose event was cancelled was logged:\n%s", strings.Join(logs, "\n"))
	}
}
