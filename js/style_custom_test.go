// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import "testing"

// React writes a custom property with style.setProperty, and the style
// sheet reads it back with var(): the name has to keep its capitals.
func TestStyleSetPropertyKeepsCustomPropertyCase(t *testing.T) {
	_, logs, _ := runJS(t, page(`
		var a = document.getElementById('d');
		a.style.setProperty('--avatarSize-regular', '24px');
		a.style.setProperty('Margin-Top', '1px');
		console.log('attr=' + a.getAttribute('style'));
		console.log('get=' + a.style.getPropertyValue('--avatarSize-regular') + '|' + a.style.getPropertyValue('--avatarsize-regular') + '|' + a.style.getPropertyValue('MARGIN-TOP'));
		console.log('removed=' + a.style.removeProperty('--avatarSize-regular') + ' ' + a.getAttribute('style'));`))
	mustHave(t, logs,
		"attr=--avatarSize-regular: 24px; margin-top: 1px",
		"get=24px||1px",
		"removed=24px margin-top: 1px")
}
