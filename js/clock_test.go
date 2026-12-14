// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"strings"
	"testing"
	"time"
)

// A timeout runs before its time, and the page's clock goes with it: a
// callback that asks the clock finds that the time it waited for has come.
func TestTimeoutBringsTheClockWithIt(t *testing.T) {
	start := time.Now()
	_, logs, _ := runJS(t, page(`
		var d0 = Date.now(), p0 = performance.now(), n0 = new Date().getTime();
		setTimeout(function () {
			console.log('elapsed=' + (Date.now() - d0 >= 5000) + ' ' + (performance.now() - p0 >= 5000) +
				' ' + (new Date().getTime() - n0 >= 5000) + ' ' + (Date.now() - d0 < 6000));
		}, 5000);
		// One of no delay moves nothing.
		setTimeout(function () { console.log('zero=' + (Date.now() - d0 < 1000)); }, 0);
	`))
	mustHave(t, logs, "elapsed=true true true true", "zero=true")
	if real := time.Since(start); real > 3*time.Second {
		t.Errorf("the timeout was waited for: %v", real)
	}
}

// A debounce re-arms itself until the clock says its wait is over. It took
// every timer job of the render when the clock did not move.
func TestDebounceEndsOnItsFirstTimeout(t *testing.T) {
	_, logs, res := runJS(t, page(`
		var start = Date.now(), turns = 0;
		function expired() {
			turns++;
			var left = 300 - (Date.now() - start);
			if (left > 0) { setTimeout(expired, left); return; }
			console.log('debounced after ' + turns);
		}
		setTimeout(expired, 300);
	`))
	mustHave(t, logs, "debounced after 1")
	if res.TimersRun > 5 {
		t.Errorf("%d timer jobs ran for one debounce", res.TimersRun)
	}
}

// A timeout for a time the render does not reach does not run, however often
// it is set again, and leaves the others their turn.
func TestTimeoutBeyondTheHorizonDoesNotRun(t *testing.T) {
	_, logs, res := runJS(t, page(`
		function hourly() { console.log('hourly ran'); setTimeout(hourly, 3600000); }
		setTimeout(hourly, 3600000);
		setTimeout(function () { console.log('far ran'); }, 61000);
		setTimeout(function () { console.log('near ran'); }, 59000);
		setTimeout(function () {
			// The clock is 59 s ahead by now: this one is out of reach too.
			setTimeout(function () { console.log('second minute ran'); }, 30000);
			setTimeout(function () { console.log('just after ran'); }, 500);
		}, 59000);
		setTimeout(function () { console.log('never mind: ' + Infinity); }, Infinity);
	`))
	mustHave(t, logs, "near ran", "just after ran")
	for _, unwanted := range []string{"hourly ran", "far ran", "second minute ran", "never mind"} {
		if has(logs, unwanted) {
			t.Errorf("%q: that timeout is beyond the render's horizon\n%s", unwanted, strings.Join(logs, "\n"))
		}
	}
	if has(logs, "timer-job cap") || res.TimersRun > 10 {
		t.Errorf("timers ran away: %d jobs\n%s", res.TimersRun, strings.Join(logs, "\n"))
	}
}

func TestClockNeverGoesFurtherThanTheHorizon(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		var d0 = Date.now(), left = 40;
		(function step() {
			if (left-- > 0) { setTimeout(step, 10000); return; }
			console.log('steps left=' + left);
		})();
		setTimeout(function () { console.log('ahead=' + (Date.now() - d0 <= 61000)); }, 0);
		var after = [];
		for (var i = 0; i < 3; i++) setTimeout(function () { after.push(Date.now() - d0 <= 61000); }, 20000 * (i + 1));
		setTimeout(function () { console.log('all within=' + after.join(',')); }, 59999);
	`))
	// Forty steps of ten seconds would be 400 s: the chain stops where the
	// minute does.
	if has(logs, "steps left=") {
		t.Errorf("a chain of timeouts went past the horizon:\n%s", strings.Join(logs, "\n"))
	}
	mustHave(t, logs, "ahead=true", "all within=true,true")
}
