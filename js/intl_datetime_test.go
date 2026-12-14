// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"testing"
	"time"
)

// The moment the tests format: Tuesday 10 November 2026, 17:32:25.678 UTC.
const intlMoment = `var when = new Date(Date.UTC(2026, 10, 10, 17, 32, 25, 678));
	function fmt(o) { o.timeZone = o.timeZone || 'UTC'; return new Intl.DateTimeFormat('en-US', o).format(when); }`

func TestIntlDateTimeFormatWritesAsEnUS(t *testing.T) {
	logs := evalLog(t, intlMoment+`
		console.log('default=' + fmt({}));
		console.log('short=' + fmt({month: 'short', day: 'numeric', year: 'numeric'}));
		console.log('long=' + fmt({month: 'long', day: 'numeric', year: 'numeric'}));
		console.log('numeric=' + fmt({month: 'numeric', day: 'numeric', year: 'numeric'}));
		console.log('padded=' + new Intl.DateTimeFormat('en-US', {month: '2-digit', day: '2-digit', year: '2-digit', timeZone: 'UTC'}).format(new Date(Date.UTC(2026, 0, 5))));
		console.log('monthDay=' + fmt({month: 'short', day: 'numeric'}));
		console.log('monthYear=' + fmt({month: 'long', year: 'numeric'}));
		console.log('weekday=' + fmt({weekday: 'long', month: 'long', day: 'numeric', year: 'numeric'}));
		console.log('weekdayShort=' + fmt({weekday: 'short', month: 'short', day: 'numeric'}));
		console.log('weekdayOnly=' + fmt({weekday: 'long'}) + ' year=' + fmt({year: 'numeric'}));
		console.log('time=' + fmt({hour: 'numeric', minute: '2-digit'}));
		console.log('seconds=' + fmt({hour: 'numeric', minute: '2-digit', second: '2-digit'}));
		console.log('hourOnly=' + fmt({hour: 'numeric'}));
		console.log('h23=' + fmt({hour: 'numeric', minute: '2-digit', hour12: false}) + ' ' + fmt({hour: '2-digit', minute: '2-digit', hourCycle: 'h23'}));
		console.log('both=' + fmt({month: 'short', day: 'numeric', year: 'numeric', hour: 'numeric', minute: '2-digit', timeZoneName: 'short'}));
		console.log('at=' + fmt({month: 'long', day: 'numeric', year: 'numeric', hour: 'numeric', minute: '2-digit'}));
		console.log('millis=' + fmt({minute: '2-digit', second: '2-digit', fractionalSecondDigits: 3}));
		console.log('noon=' + new Intl.DateTimeFormat('en-US', {hour: 'numeric', minute: '2-digit', timeZone: 'UTC'}).format(new Date(Date.UTC(2026, 0, 1, 12, 5))));
		console.log('midnight=' + new Intl.DateTimeFormat('en-US', {hour: 'numeric', minute: '2-digit', timeZone: 'UTC'}).format(new Date(Date.UTC(2026, 0, 1, 0, 5))));`)
	for _, want := range []string{
		"default=11/10/2026",
		"short=Nov 10, 2026",
		"long=November 10, 2026",
		"numeric=11/10/2026",
		"padded=01/05/26",
		"monthDay=Nov 10",
		"monthYear=November 2026",
		"weekday=Tuesday, November 10, 2026",
		"weekdayShort=Tue, Nov 10",
		"weekdayOnly=Tuesday year=2026",
		"time=5:32 PM",
		"seconds=5:32:25 PM",
		"hourOnly=5 PM",
		"h23=17:32 17:32",
		"both=Nov 10, 2026, 5:32 PM UTC",
		"at=November 10, 2026 at 5:32 PM",
		"millis=32:25.678",
		"noon=12:05 PM",
		"midnight=12:05 AM",
	} {
		wantLog(t, logs, want)
	}
}

func TestIntlDateTimeFormatStyles(t *testing.T) {
	logs := evalLog(t, intlMoment+`
		console.log('full=' + fmt({dateStyle: 'full'}));
		console.log('long=' + fmt({dateStyle: 'long'}));
		console.log('medium=' + fmt({dateStyle: 'medium'}));
		console.log('short=' + fmt({dateStyle: 'short'}));
		console.log('time=' + fmt({timeStyle: 'short'}) + '|' + fmt({timeStyle: 'medium'}) + '|' + fmt({timeStyle: 'long'}));
		console.log('both=' + fmt({dateStyle: 'medium', timeStyle: 'short'}));`)
	for _, want := range []string{
		"full=Tuesday, November 10, 2026",
		"long=November 10, 2026",
		"medium=Nov 10, 2026",
		"short=11/10/26",
		"time=5:32 PM|5:32:25 PM|5:32:25 PM UTC",
		"both=Nov 10, 2026, 5:32 PM",
	} {
		wantLog(t, logs, want)
	}
}

// A format reads the clock in the zone it is given, and names it as en-US
// does: the offset, but for the zones the United States has names for.
func TestIntlDateTimeFormatTimeZones(t *testing.T) {
	for _, zone := range []string{"Europe/Madrid", "America/New_York", "Asia/Kolkata"} {
		if _, err := time.LoadLocation(zone); err != nil {
			t.Skipf("no time zone data for %s: %v", zone, err)
		}
	}
	logs := evalLog(t, intlMoment+`
		var o = {month: 'short', day: 'numeric', year: 'numeric', hour: 'numeric', minute: '2-digit', timeZoneName: 'short'};
		function at(zone, name) { o.timeZone = zone; o.timeZoneName = name || 'short'; return new Intl.DateTimeFormat('en-US', o).format(when); }
		console.log('madrid=' + at('Europe/Madrid'));
		console.log('newYork=' + at('America/New_York'));
		console.log('kolkata=' + at('Asia/Kolkata'));
		console.log('offsets=' + at('Europe/Madrid', 'longOffset') + '|' + at('America/New_York', 'shortOffset') + '|' + at('UTC', 'shortOffset'));
		console.log('summer=' + new Intl.DateTimeFormat('en-US', {hour: 'numeric', timeZone: 'Europe/Madrid', timeZoneName: 'short'}).format(new Date(Date.UTC(2026, 6, 1, 10))));
		console.log('resolved=' + new Intl.DateTimeFormat('en-US', {timeZone: 'Europe/Madrid', hour: 'numeric'}).resolvedOptions().timeZone);
		console.log('local=' + (typeof new Intl.DateTimeFormat().resolvedOptions().timeZone));
		try { new Intl.DateTimeFormat('en-US', {timeZone: 'not a zone'}); } catch (e) { console.log('bad=' + e.name); }`)
	for _, want := range []string{
		"madrid=Nov 10, 2026, 6:32 PM GMT+1",
		"newYork=Nov 10, 2026, 12:32 PM EST",
		"kolkata=Nov 10, 2026, 11:02 PM GMT+5:30",
		"offsets=Nov 10, 2026, 6:32 PM GMT+01:00|Nov 10, 2026, 12:32 PM GMT-5|Nov 10, 2026, 5:32 PM GMT",
		"summer=12 PM GMT+2",
		"resolved=Europe/Madrid",
		"local=string",
		"bad=RangeError",
	} {
		wantLog(t, logs, want)
	}
}

// Libraries read a date's fields in a zone off formatToParts, by type.
func TestIntlDateTimeFormatToParts(t *testing.T) {
	logs := evalLog(t, intlMoment+`
		var parts = new Intl.DateTimeFormat('en-US', {timeZone: 'UTC', hour12: false, year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit'}).formatToParts(when);
		var by = {};
		parts.forEach(function (p) { if (p.type !== 'literal') by[p.type] = p.value; });
		console.log('parts=' + [by.year, by.month, by.day, by.hour, by.minute, by.second].join('-'));
		console.log('types=' + new Intl.DateTimeFormat('en-US', {timeZone: 'UTC', month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit', timeZoneName: 'short'}).formatToParts(when).map(function (p) { return p.type; }).join(','));
		console.log('invalid=' + new Intl.DateTimeFormat('en-US').format(new Date(NaN)) + ' ' + new Intl.DateTimeFormat('en-US').formatToParts(new Date(NaN)).length);`)
	wantLog(t, logs, "parts=2026-11-10-17-32-25")
	wantLog(t, logs, "types=month,literal,day,literal,hour,literal,minute,literal,dayPeriod,literal,timeZoneName")
	wantLog(t, logs, "invalid=Invalid Date 1")
}

// Date's own toLocale methods take the format's two arguments.
func TestDateToLocaleStringTakesOptions(t *testing.T) {
	logs := evalLog(t, intlMoment+`
		console.log('date=' + when.toLocaleDateString('en', {month: 'short', day: 'numeric', year: 'numeric', timeZone: 'UTC'}));
		console.log('dateDefault=' + when.toLocaleDateString('en-US', {timeZone: 'UTC'}));
		console.log('dateHour=' + when.toLocaleDateString('en-US', {hour: 'numeric', timeZone: 'UTC'}));
		console.log('time=' + when.toLocaleTimeString('en-US', {timeZone: 'UTC'}));
		console.log('timeShort=' + when.toLocaleTimeString('en-US', {hour: 'numeric', minute: '2-digit', timeZone: 'UTC'}));
		console.log('all=' + when.toLocaleString('en-US', {timeZone: 'UTC'}));
		console.log('allDate=' + when.toLocaleString('en-US', {dateStyle: 'medium', timeZone: 'UTC'}));
		console.log('invalid=' + new Date(NaN).toLocaleDateString());
		console.log('bare=' + (when.toLocaleString().indexOf('2026') > 0));
		try { Date.prototype.toLocaleDateString.call({}); } catch (e) { console.log('this=' + e.name); }`)
	for _, want := range []string{
		"date=Nov 10, 2026",
		"dateDefault=11/10/2026",
		"dateHour=11/10/2026, 5 PM",
		"time=5:32:25 PM",
		"timeShort=5:32 PM",
		"all=11/10/2026, 5:32:25 PM",
		"allDate=Nov 10, 2026",
		"invalid=Invalid Date",
		"bare=true",
		"this=TypeError",
	} {
		wantLog(t, logs, want)
	}
}

// A format that names no zone reads the clock where Date does.
func TestIntlDateTimeFormatAgreesWithDate(t *testing.T) {
	logs := evalLog(t, `
		var d = new Date(2026, 10, 10, 9, 5, 0);
		console.log('agree=' + new Intl.DateTimeFormat('en-US', {hour: '2-digit', minute: '2-digit', hour12: false}).format(d));
		console.log('day=' + d.toLocaleDateString('en-US'));`)
	wantLog(t, logs, "agree=09:05")
	wantLog(t, logs, "day=11/10/2026")
}

func TestIntlRelativeTimeFormatNumericAuto(t *testing.T) {
	logs := evalLog(t, `
		var r = new Intl.RelativeTimeFormat('en', {numeric: 'auto'});
		console.log('words=' + [r.format(-1, 'month'), r.format(1, 'year'), r.format(-1, 'day'), r.format(0, 'day'), r.format(1, 'day'), r.format(0, 'second'), r.format(0, 'week')].join('|'));
		console.log('counted=' + [r.format(-2, 'month'), r.format(-1, 'hour'), r.format(1, 'minute'), r.format(3, 'days')].join('|'));
		console.log('always=' + new Intl.RelativeTimeFormat('en').format(-1, 'month'));
		console.log('resolved=' + r.resolvedOptions().numeric);`)
	wantLog(t, logs, "words=last month|next year|yesterday|today|tomorrow|now|this week")
	wantLog(t, logs, "counted=2 months ago|1 hour ago|in 1 minute|in 3 days")
	wantLog(t, logs, "always=1 month ago")
	wantLog(t, logs, "resolved=auto")
}
