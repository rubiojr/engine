// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"strings"
	"testing"
)

// A script that adds a stylesheet waits for its load, with a timeout in case
// it never comes: that is how a bundler loads the CSS of a chunk.
func TestInsertedStylesheetLinkFiresLoad(t *testing.T) {
	_, logs, _ := runJS(t, `<html><head><link id="parsed" rel="stylesheet" href="/parsed.css"></head><body><script>
		var order = [];
		function wait(link, label) {
			var timer = setTimeout(function () { order.push(label + ':timeout'); }, 5000);
			link.onload = function (e) { clearTimeout(timer); order.push(label + ':' + e.type); };
			link.onerror = function () { clearTimeout(timer); order.push(label + ':error'); };
		}
		var sheet = document.createElement('link');
		sheet.rel = 'stylesheet';
		sheet.href = '/chunk.css';
		wait(sheet, 'sheet');
		document.head.appendChild(sheet);

		var preload = document.createElement('link');
		preload.rel = 'preload';
		preload.setAttribute('as', 'style');
		preload.href = '/later.css';
		preload.addEventListener('load', function () { order.push('preload:load'); });
		document.head.insertBefore(preload, sheet);

		var icon = document.createElement('link');
		icon.rel = 'icon';
		icon.href = '/favicon.ico';
		wait(icon, 'icon');
		document.head.appendChild(icon);

		var detached = document.createElement('link');
		detached.rel = 'stylesheet';
		detached.href = '/never.css';
		wait(detached, 'detached');
		document.createElement('div').appendChild(detached);

		wait(document.getElementById('parsed'), 'parsed');
		setTimeout(function () { console.log('order=' + order.join(' ')); }, 6000);
	</script></body></html>`)
	var got string
	for _, l := range logs {
		if i := strings.Index(l, "order="); i >= 0 {
			got = l[i+len("order="):]
		}
	}
	// The two that fetch something hear of it before any timeout; the others
	// are left to their timeouts, as in a browser.
	if !strings.HasPrefix(got, "sheet:load preload:load ") && !strings.HasPrefix(got, "preload:load sheet:load ") {
		t.Errorf("order = %q, want the two loads first", got)
	}
	for _, want := range []string{"icon:timeout", "detached:timeout", "parsed:timeout"} {
		if !strings.Contains(got, want) {
			t.Errorf("order = %q, want %q in it", got, want)
		}
	}
	if strings.Contains(got, "sheet:timeout") || strings.Count(got, "sheet:load") != 1 {
		t.Errorf("order = %q: the stylesheet's load should be heard once, and no timeout", got)
	}
}
