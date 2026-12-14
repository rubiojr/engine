// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import "testing"

// A page sizes an image by setting a parameter on the URL it parsed and
// reading the URL back, so the parameters and the URL have to be one.
func TestURLSearchParamsWriteThrough(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		var u = new URL('https://img.example/u/1?v=4');
		u.searchParams.has('size') || u.searchParams.set('size', String(2 * 20));
		console.log('set=' + u.toString());
		u.searchParams.append('q', 'a b');
		console.log('append=' + u.search);
		u.searchParams.delete('v');
		console.log('delete=' + u.href);
		console.log('same=' + (u.searchParams === u.searchParams));
		u.search = '?x=1&y=2';
		console.log('search=' + u.searchParams.get('y') + ' ' + u.searchParams.has('size'));
		u.href = 'https://other.example/p?z=9';
		console.log('href=' + u.searchParams.get('z') + ' ' + u.host);
		u.search = '';
		console.log('empty=' + u.href + ' ' + [...u.searchParams].length);`))
	mustHave(t, logs,
		"set=https://img.example/u/1?v=4&size=40",
		"append=?v=4&size=40&q=a+b",
		"delete=https://img.example/u/1?size=40&q=a+b",
		"same=true",
		"search=2 false",
		"href=9 other.example",
		"empty=https://other.example/p 0")
}

func TestURLMembers(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		var u = new URL('HTTPS://User:Pw@Example.COM:443/a%20b/c d?q=x y#Frag');
		console.log('parts=' + [u.protocol, u.username, u.password, u.host, u.hostname, u.port, u.pathname, u.search, u.hash, u.origin].join('|'));
		console.log('href=' + u.href);
		console.log('json=' + JSON.stringify({u: u}));
		console.log('str=' + String(u) + ' ' + (u instanceof URL));
		console.log('bare=' + new URL('https://example.com').href + ' ' + new URL('https://example.com').pathname);
		console.log('port=' + new URL('http://example.com:8080/x').host);
		console.log('rel=' + new URL('../x?y#z', 'https://example.com/a/b/c').href);
		console.log('mail=' + new URL('mailto:someone@example.com').pathname);
		console.log('proto=' + ('searchParams' in URL.prototype) + ' ' + (typeof URL.prototype.toJSON));
		console.log('keys=' + Object.keys(u).length);`))
	mustHave(t, logs,
		"parts=https:|User|Pw|example.com|example.com||/a%20b/c%20d|?q=x%20y|#Frag|https://example.com",
		"href=https://User:Pw@example.com/a%20b/c%20d?q=x%20y#Frag",
		`json={"u":"https://User:Pw@example.com/a%20b/c%20d?q=x%20y#Frag"}`,
		"str=https://User:Pw@example.com/a%20b/c%20d?q=x%20y#Frag true",
		"bare=https://example.com/ /",
		"port=example.com:8080",
		"rel=https://example.com/a/x?y#z",
		"mail=someone@example.com",
		"proto=true function",
		"keys=0")
}

func TestURLSetters(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		var u = new URL('https://example.com/a?b#c');
		u.pathname = '/x y/z?w';
		u.hash = 'top';
		u.port = '8443';
		console.log('one=' + u.href);
		u.hostname = 'Other.example';
		u.protocol = 'http:';
		u.port = '80';
		u.hash = '';
		console.log('two=' + u.href);
		u.host = 'third.example:81';
		u.username = 'me';
		console.log('three=' + u.href);
		u.protocol = 'mailto';
		console.log('four=' + u.protocol);`))
	mustHave(t, logs,
		"one=https://example.com:8443/x%20y/z%3Fw?b#top",
		"two=http://other.example/x%20y/z%3Fw?b",
		"three=http://me@third.example:81/x%20y/z%3Fw?b",
		"four=http:")
}

// `new URL` throws for what is no absolute URL, which is how a script
// tells a path from an address.
func TestURLRefusesWhatIsNoURL(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		function tried(f) { try { return String(f()); } catch (e) { return e.name; } }
		console.log('path=' + tried(function () { return new URL('/just/a/path'); }));
		console.log('empty=' + tried(function () { return new URL(''); }));
		console.log('base=' + tried(function () { return new URL('/p', 'not a base'); }));
		console.log('nohost=' + tried(function () { return new URL('https://'); }));
		console.log('href=' + tried(function () { var u = new URL('https://example.com/'); u.href = 'nope'; return u; }));
		console.log('ok=' + tried(function () { return new URL('/p', 'https://example.com/a'); }));
		console.log('undef=' + tried(function () { return new URL('https://example.com/p', undefined); }));
		console.log('percent=' + tried(function () { return new URL('https://example.com/100%'); }));
		console.log('can=' + URL.canParse('/p') + ' ' + URL.canParse('/p', 'https://example.com') + ' ' + URL.canParse('https://example.com'));
		console.log('parse=' + URL.parse('/p') + ' ' + URL.parse('/p', 'https://example.com').href + ' ' + (URL.parse('x:y') instanceof URL));
		console.log('this=' + tried(function () { return Object.getOwnPropertyDescriptor(URL.prototype, 'href').get.call({}); }));`))
	mustHave(t, logs,
		"path=TypeError", "empty=TypeError", "base=TypeError", "nohost=TypeError", "href=TypeError",
		"ok=https://example.com/p",
		"undef=https://example.com/p",
		"percent=https://example.com/100%25",
		"can=false true true",
		"parse=null https://example.com/p true",
		"this=TypeError")
}

func TestURLSearchParamsCopiesAnother(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		var u = new URL('https://example.com/?a=1&b=2&a=3');
		var copy = new URLSearchParams(u.searchParams);
		copy.set('b', 'changed');
		console.log('copy=' + copy.toString() + ' url=' + u.search);
		var again = new URLSearchParams(new URLSearchParams({x: '1'}));
		console.log('again=' + again.toString());`))
	mustHave(t, logs, "copy=a=1&b=changed&a=3 url=?a=1&b=2&a=3", "again=x=1")
}

func TestURLSubclass(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		class Route extends URL { get first() { return this.pathname.split('/')[1]; } }
		var r = new Route('/repo/tree', 'https://example.com');
		console.log('sub=' + r.first + ' ' + (r instanceof URL) + ' ' + r.href);`))
	mustHave(t, logs, "sub=repo true https://example.com/repo/tree")
}
