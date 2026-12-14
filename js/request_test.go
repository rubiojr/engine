// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"net/http"
	"testing"
)

func TestRequestHasWhatItWasMadeWith(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		var plain = new Request('/data?q=1');
		console.log('plain=' + plain.url + ' ' + plain.method + ' ' + (plain instanceof Request) +
			' ' + plain.signal.aborted + ' ' + plain.credentials + ' ' + plain.headers.get('accept'));
		var ctrl = new AbortController();
		var post = new Request('https://other.example/api', {
			method: 'post', headers: {'X-Token': 't', 'Content-Type': 'text/plain'}, body: 'payload',
			signal: ctrl.signal, credentials: 'include'
		});
		console.log('post=' + post.url + ' ' + post.method + ' ' + post.headers.get('x-token') +
			' ' + (post.signal === ctrl.signal) + ' ' + post.credentials);
		post.text().then(function (body) { console.log('body=' + body); });
		var copy = post.clone();
		copy.headers.set('x-token', 'changed');
		console.log('clone=' + copy.url + ' ' + copy.method + ' ' + post.headers.get('x-token') + ' ' + (copy.signal === ctrl.signal));
		var from = new Request(post, {method: 'PUT'});
		console.log('from=' + from.url + ' ' + from.method + ' ' + from.headers.get('content-type'));
		ctrl.abort();
		console.log('aborted=' + post.signal.aborted + ' ' + from.signal.aborted);
		try { new Request('/x', {body: 'b'}); } catch (e) { console.log('getbody=' + e.name); }
		console.log('custom=' + new Request('/x', {method: 'patch'}).method);
	`))
	mustHave(t, logs,
		"plain=https://ex.com/data?q=1 GET true false same-origin null",
		"post=https://other.example/api POST t true include",
		"body=payload",
		"clone=https://other.example/api POST t true",
		"from=https://other.example/api PUT text/plain",
		"aborted=true true",
		"getbody=TypeError",
		"custom=patch",
	)
}

func TestFetchTakesARequest(t *testing.T) {
	srv := netServer()
	defer srv.Close()
	logs, _ := runNet(t, srv, http.DefaultClient, `
		var req = new Request('/echo', {method: 'POST', headers: {'X-Custom': 'from-request'}, body: 'sent'});
		fetch(req).then(function (r) {
			console.log('request=' + r.headers.get('x-method') + ' ' + r.headers.get('x-custom'));
			return r.text();
		}).then(function (body) { console.log('body=' + body); });
		req.headers.set('X-Custom', 'set-later');
		fetch(req, {body: 'other'}).then(function (r) {
			console.log('init=' + r.headers.get('x-custom'));
			return r.text();
		}).then(function (body) { console.log('init-body=' + body); });
		var ctrl = new AbortController();
		ctrl.abort('given up');
		fetch(new Request('/x.txt', {signal: ctrl.signal})).then(
			function () { console.log('unexpected'); },
			function (reason) { console.log('rejected=' + reason); });
	`)
	mustHave(t, logs, "request=POST from-request", "body=sent", "init=set-later", "init-body=other", "rejected=given up")
}

func TestAbortSignalTellsItsListeners(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		var ctrl = new AbortController(), signal = ctrl.signal, heard = [];
		console.log('is=' + (signal instanceof AbortSignal) + ' ' + (signal instanceof EventTarget));
		function removed() { heard.push('removed'); }
		signal.onabort = function () { heard.push('on'); };
		signal.addEventListener('abort', function (e) { heard.push('first:' + (e.target === signal) + ':' + e.type); });
		signal.addEventListener('abort', removed);
		signal.addEventListener('abort', {handleEvent: function () { heard.push('object'); }}, {once: true});
		signal.removeEventListener('abort', removed);
		try { signal.throwIfAborted(); heard.push('not yet'); } catch (e) { heard.push('threw early'); }
		ctrl.abort(new Error('why'));
		ctrl.abort();
		try { signal.throwIfAborted(); } catch (e) { heard.push('threw:' + e.message); }
		console.log('heard=' + heard.join(','));

		var gone = AbortSignal.abort('already');
		console.log('static=' + gone.aborted + ':' + gone.reason);
		var a = new AbortController(), b = new AbortController();
		var any = AbortSignal.any([a.signal, b.signal]);
		any.addEventListener('abort', function () { console.log('any=' + any.reason); });
		console.log('any-before=' + any.aborted);
		b.abort('second');
		console.log('any-of-aborted=' + AbortSignal.any([gone, a.signal]).reason);
		var timed = AbortSignal.timeout(50);
		timed.addEventListener('abort', function () { console.log('timeout=' + timed.reason.name); });
		console.log('timed-before=' + timed.aborted);
	`))
	mustHave(t, logs,
		"is=true true",
		"heard=not yet,on,first:true:abort,object,threw:why",
		"static=true:already",
		"any-before=false",
		"any=second",
		"any-of-aborted=already",
		"timed-before=false",
		"timeout=TimeoutError",
	)
}
