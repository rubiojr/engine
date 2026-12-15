// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package css

import "sync"

// A page is cascaded many times over, each time from the text of the same
// style sheets: parsedSheet keeps the rules of the last sheets parsed, by
// their text and by what of the Media a parse reads: not its Advance,
// which only the cascade uses, for lengths in ch.
type sheetKey struct {
	src, typ, scheme string
	width, scale     float64
}

const sheetCacheSize = 128

var sheetCache = struct {
	sync.Mutex
	m     map[sheetKey][]Rule
	order []sheetKey
}{m: map[sheetKey][]Rule{}}

func parsedSheet(src string, m Media) []Rule {
	k := sheetKey{src, m.Type, m.ColorScheme, m.Width, m.Scale}
	sheetCache.Lock()
	rules, ok := sheetCache.m[k]
	sheetCache.Unlock()
	if ok {
		return rules
	}
	rules = ParseStylesheetMedia(src, m)
	sheetCache.Lock()
	if _, dup := sheetCache.m[k]; !dup {
		if len(sheetCache.order) >= sheetCacheSize {
			delete(sheetCache.m, sheetCache.order[0])
			sheetCache.order = sheetCache.order[1:]
		}
		sheetCache.m[k] = rules
		sheetCache.order = append(sheetCache.order, k)
	}
	sheetCache.Unlock()
	return rules
}
