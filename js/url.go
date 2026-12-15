// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"net/url"
	"strings"

	"github.com/go-webengine/engine/internal/jsvm"
)

// urlState is what a URL object stands for: the parsed URL, and its
// searchParams once a script has asked for them. The two are one record,
// as the URL Standard has them (§6.1, "URL class"): setting a parameter
// rewrites the URL's query and setting the query rewrites the parameters.
// A page builds an address that way, `u.searchParams.set("size", "40")`
// and then `u.toString()`, and a URL that kept the two apart handed back
// the address it started with.
type urlState struct {
	u      *url.URL
	pairs  *[]kvPair
	params *jsvm.Object
}

// urlConstructor is the URL global: `new URL(url, base)` and the statics
// canParse and parse. The object it makes keeps its urlState under a
// symbol no script has, and the members live on URL.prototype, where a
// script looks for them (`"searchParams" in URL.prototype`).
func (b *binder) urlConstructor() *jsvm.Object {
	key := jsvm.NewSymbol("url")
	state := func(this jsvm.Value) *urlState {
		if o, ok := this.(*jsvm.Object); ok {
			if v := o.GetSymbol(key); v != nil {
				if st, ok := v.Export().(*urlState); ok {
					return st
				}
			}
		}
		panic(b.vm.NewTypeError("Illegal invocation"))
	}
	parse := func(call interface{ Argument(int) jsvm.Value }) (*url.URL, bool) {
		base, hasBase := "", false
		if v := call.Argument(1); !jsvm.IsUndefined(v) {
			base, hasBase = v.String(), true
		}
		return parseURL(call.Argument(0).String(), base, hasBase)
	}
	ctor := b.vm.ToValue(func(call jsvm.ConstructorCall) *jsvm.Object {
		u, ok := parse(call)
		if !ok {
			panic(b.vm.NewTypeError("Failed to construct 'URL': Invalid URL"))
		}
		_ = call.This.DefineDataPropertySymbol(key, b.vm.ToValue(&urlState{u: u}), jsvm.FlagFalse, jsvm.FlagFalse, jsvm.FlagFalse)
		return call.This
	}).ToObject(b.vm)
	proto := ctor.Get("prototype").ToObject(b.vm)

	ctor.Set("canParse", func(call jsvm.FunctionCall) jsvm.Value {
		_, ok := parse(call)
		return b.vm.ToValue(ok)
	})
	ctor.Set("parse", func(call jsvm.FunctionCall) jsvm.Value {
		u, ok := parse(call)
		if !ok {
			return jsvm.Null()
		}
		o := b.vm.CreateObject(proto)
		_ = o.DefineDataPropertySymbol(key, b.vm.ToValue(&urlState{u: u}), jsvm.FlagFalse, jsvm.FlagFalse, jsvm.FlagFalse)
		return o
	})

	// member defines one accessor of URL.prototype: get reads the URL, and
	// set, when the member can be written, changes it and brings the
	// searchParams along.
	member := func(name string, get func(*url.URL) string, set func(*url.URL, string)) {
		getter := b.vm.ToValue(func(call jsvm.FunctionCall) jsvm.Value {
			return b.vm.ToValue(get(state(call.This).u))
		})
		var setter jsvm.Value
		if set != nil {
			setter = b.vm.ToValue(func(call jsvm.FunctionCall) jsvm.Value {
				st := state(call.This)
				set(st.u, call.Argument(0).String())
				st.queryChanged()
				return jsvm.Undefined()
			})
		}
		_ = proto.DefineAccessorProperty(name, getter, setter, jsvm.FlagTrue, jsvm.FlagTrue)
	}
	member("href", (*url.URL).String, func(u *url.URL, v string) {
		parsed, ok := parseURL(v, "", false)
		if !ok {
			panic(b.vm.NewTypeError("Failed to set the 'href' property on 'URL': Invalid URL"))
		}
		*u = *parsed
	})
	member("origin", origin, nil)
	member("protocol", func(u *url.URL) string { return u.Scheme + ":" }, setURLProtocol)
	member("username", func(u *url.URL) string { return u.User.Username() }, func(u *url.URL, v string) {
		pass, _ := u.User.Password()
		setURLUser(u, v, pass)
	})
	member("password", func(u *url.URL) string {
		pass, _ := u.User.Password()
		return pass
	}, func(u *url.URL, v string) {
		setURLUser(u, u.User.Username(), v)
	})
	member("host", func(u *url.URL) string { return u.Host }, func(u *url.URL, v string) {
		setURLHost(u, v)
	})
	member("hostname", (*url.URL).Hostname, func(u *url.URL, v string) {
		if port := u.Port(); port != "" && !strings.Contains(v, ":") {
			v += ":" + port
		}
		setURLHost(u, v)
	})
	member("port", (*url.URL).Port, setURLPort)
	member("pathname", urlPathname, setURLPathname)
	member("search", func(u *url.URL) string { return withPrefix("?", u.RawQuery) }, func(u *url.URL, v string) {
		u.RawQuery = escapeURLQuery(strings.TrimPrefix(v, "?"))
		u.ForceQuery = false
	})
	member("hash", func(u *url.URL) string { return withPrefix("#", u.EscapedFragment()) }, func(u *url.URL, v string) {
		setURLFragment(u, strings.TrimPrefix(v, "#"))
	})
	_ = proto.DefineAccessorProperty("searchParams", b.vm.ToValue(func(call jsvm.FunctionCall) jsvm.Value {
		st := state(call.This)
		if st.params == nil {
			pairs := decodeSearchParams(st.u.RawQuery)
			st.pairs = &pairs
			st.params = b.searchParamsObject(st.pairs, func() {
				st.u.RawQuery = encodeSearchParams(*st.pairs)
				st.u.ForceQuery = false
			})
		}
		return st.params
	}), nil, jsvm.FlagTrue, jsvm.FlagTrue)
	href := func(call jsvm.FunctionCall) jsvm.Value {
		return b.vm.ToValue(state(call.This).u.String())
	}
	proto.Set("toString", href)
	proto.Set("toJSON", href)
	return ctor
}

// queryChanged brings the searchParams, once there are any, in line with
// a query a setter of the URL may have changed.
func (st *urlState) queryChanged() {
	if st.pairs != nil {
		*st.pairs = decodeSearchParams(st.u.RawQuery)
	}
}

// parseURL parses ref, against base when there is one, as `new URL` does
// (URL Standard §4.4, "URL parsing"), and says whether there was a URL in
// it: a relative reference with nothing to resolve it against, or a base
// that is no absolute URL, is none, and the constructor throws for it,
// which is how a script asks whether a string is an absolute URL.
func parseURL(ref, base string, hasBase bool) (*url.URL, bool) {
	r, err := url.Parse(cleanURLInput(ref))
	if err != nil {
		return nil, false
	}
	if hasBase {
		bu, ok := parseURL(base, "", false)
		if !ok {
			return nil, false
		}
		if bu.Opaque != "" && !r.IsAbs() {
			// Nothing but a fragment resolves against a URL with an
			// opaque path, such as about:blank.
			if r.Host != "" || r.Path != "" || r.RawQuery != "" {
				return nil, false
			}
			out := *bu
			out.Fragment, out.RawFragment = r.Fragment, r.RawFragment
			return &out, true
		}
		r = bu.ResolveReference(r)
	}
	if r.Scheme == "" {
		return nil, false
	}
	if !normalizeURL(r) {
		return nil, false
	}
	return r, true
}

// cleanURLInput removes what the URL parser removes before it starts: C0
// controls and spaces around the input, and tabs and newlines anywhere in
// it. It also escapes a "%" that starts no escape, which the standard
// leaves alone and net/url refuses.
func cleanURLInput(s string) string {
	s = strings.TrimFunc(s, func(r rune) bool { return r <= 0x20 })
	if strings.ContainsAny(s, "\t\n\r") {
		s = strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(s)
	}
	if !strings.Contains(s, "%") {
		return s
	}
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		sb.WriteByte(s[i])
		if s[i] == '%' && (i+2 >= len(s) || !isHexDigit(s[i+1]) || !isHexDigit(s[i+2])) {
			sb.WriteString("25")
		}
	}
	return sb.String()
}

func isHexDigit(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// specialSchemes are the URL Standard's special schemes (§4.2) and their
// default ports; file has none.
var specialSchemes = map[string]string{
	"http": "80", "https": "443", "ws": "80", "wss": "443", "ftp": "21", "file": "",
}

// normalizeURL puts a parsed URL in the form the standard serializes: a
// special scheme has a lower-case host, no default port, and "/" for an
// empty path. It reports false for a URL the standard has no place for,
// an http URL without a host.
func normalizeURL(u *url.URL) bool {
	u.Scheme = strings.ToLower(u.Scheme)
	port, special := specialSchemes[u.Scheme]
	if !special {
		return true
	}
	if u.Opaque != "" {
		// "https:example.com/x" names the host all the same.
		again, err := url.Parse(u.Scheme + "://" + strings.TrimLeft(u.Opaque, "/") + withPrefix("?", u.RawQuery))
		if err != nil {
			return false
		}
		again.Fragment, again.RawFragment = u.Fragment, u.RawFragment
		*u = *again
	}
	if u.Host == "" && u.Scheme != "file" {
		return false
	}
	u.Host = strings.ToLower(u.Host)
	if port != "" && u.Port() == port {
		u.Host = strings.TrimSuffix(u.Host, ":"+port)
	}
	if u.Path == "" {
		u.Path = "/"
	}
	u.RawQuery = escapeURLQuery(u.RawQuery)
	return true
}

// escapeURLQuery escapes what the standard's query percent-encode set has
// that a query written by hand most often carries: spaces and quotes.
func escapeURLQuery(q string) string {
	if !strings.ContainsAny(q, " \"<>") {
		return q
	}
	return strings.NewReplacer(" ", "%20", `"`, "%22", "<", "%3C", ">", "%3E").Replace(q)
}

// urlPathname is the pathname member: the escaped path, or for a URL
// without one, such as mailto:someone@example.com, what follows the scheme.
func urlPathname(u *url.URL) string {
	if u.Opaque != "" {
		return u.Opaque
	}
	return u.EscapedPath()
}

func setURLProtocol(u *url.URL, v string) {
	v, _, _ = strings.Cut(v, ":")
	v = strings.ToLower(v)
	if v == "" || !validURLScheme(v) {
		return
	}
	// A URL does not move between the special schemes and the rest.
	_, was := specialSchemes[u.Scheme]
	_, is := specialSchemes[v]
	if was != is {
		return
	}
	u.Scheme = v
	normalizeURL(u)
}

func validURLScheme(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		letter := c >= 'a' && c <= 'z'
		if !letter && (i == 0 || !(c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.')) {
			return false
		}
	}
	return true
}

func setURLUser(u *url.URL, name, pass string) {
	if u.Host == "" || u.Scheme == "file" {
		return
	}
	switch {
	case name == "" && pass == "":
		u.User = nil
	case pass == "":
		u.User = url.User(name)
	default:
		u.User = url.UserPassword(name, pass)
	}
}

func setURLHost(u *url.URL, v string) {
	if u.Opaque != "" {
		return
	}
	v, _, _ = strings.Cut(v, "/")
	if _, special := specialSchemes[u.Scheme]; special && v == "" && u.Scheme != "file" {
		return
	}
	if strings.ContainsAny(v, " ?#@\\") {
		return
	}
	u.Host = v
	normalizeURL(u)
}

func setURLPort(u *url.URL, v string) {
	if u.Host == "" || u.Scheme == "file" {
		return
	}
	digits := 0
	for digits < len(v) && v[digits] >= '0' && v[digits] <= '9' {
		digits++
	}
	host := u.Host
	if port := u.Port(); port != "" {
		host = strings.TrimSuffix(host, ":"+port)
	}
	switch {
	case v == "":
		u.Host = host
	case digits == 0 || digits > 5:
		return
	default:
		u.Host = host + ":" + v[:digits]
	}
	normalizeURL(u)
}

func setURLPathname(u *url.URL, v string) {
	if u.Opaque != "" {
		return
	}
	if _, special := specialSchemes[u.Scheme]; special && !strings.HasPrefix(v, "/") {
		v = "/" + v
	}
	v = strings.NewReplacer("?", "%3F", "#", "%23").Replace(cleanURLInput(v))
	path, err := url.PathUnescape(v)
	if err != nil {
		path = v
	}
	u.Path, u.RawPath = path, v
}

func setURLFragment(u *url.URL, v string) {
	fragment, err := url.PathUnescape(v)
	if err != nil {
		fragment = v
	}
	u.Fragment, u.RawFragment = fragment, v
}
