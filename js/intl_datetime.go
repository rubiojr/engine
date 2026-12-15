// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-webengine/engine/internal/jsvm"
)

// dateFormat is what an Intl.DateTimeFormat resolved its options to: which
// components it writes and how, and the time zone it reads the clock in.
// It writes dates as en-US does, the one locale this Intl speaks.
type dateFormat struct {
	loc  *time.Location
	zone string // the zone's name, as resolvedOptions reports it

	weekday, year, month, day string
	hour, minute, second      string
	fraction                  int // fractionalSecondDigits
	hour12                    bool
	zoneName                  string // timeZoneName
}

// datePart is one part of a formatted date, as formatToParts lists them.
type datePart struct{ kind, value string }

// newDateFormat reads a DateTimeFormat's options (ECMA-402 §11.1.2,
// CreateDateTimeFormat). required and defaults are the two arguments the
// callers differ by: the constructor and toLocaleString want any component
// and toLocaleDateString a date one, and when the options name none of
// the wanted kind, defaults says which to write: "date", "time" or "all".
func (b *binder) newDateFormat(options jsvm.Value, required, defaults string) *dateFormat {
	f := &dateFormat{loc: time.Local, zone: localZoneName(), hour12: true}
	opts, _ := options.(*jsvm.Object)
	get := func(key string) string {
		if opts == nil {
			return ""
		}
		v := opts.Get(key)
		if v == nil || jsvm.IsUndefined(v) {
			return ""
		}
		return v.String()
	}
	f.weekday, f.year, f.month, f.day = get("weekday"), get("year"), get("month"), get("day")
	f.hour, f.minute, f.second = get("hour"), get("minute"), get("second")
	f.zoneName = get("timeZoneName")
	if n, err := strconv.Atoi(get("fractionalSecondDigits")); err == nil {
		f.fraction = max(0, min(n, 3))
	}
	switch get("hourCycle") {
	case "h23", "h24":
		f.hour12 = false
	}
	if get("hour12") != "" {
		f.hour12 = opts.Get("hour12").ToBoolean()
	}
	if name := get("timeZone"); name != "" {
		loc, zone, ok := loadZone(name)
		if !ok {
			panic(b.rangeError("Invalid time zone specified: " + name))
		}
		f.loc, f.zone = loc, zone
	}

	dateStyle, timeStyle := get("dateStyle"), get("timeStyle")
	switch dateStyle {
	case "full":
		f.weekday, f.month, f.day, f.year = "long", "long", "numeric", "numeric"
	case "long":
		f.month, f.day, f.year = "long", "numeric", "numeric"
	case "medium":
		f.month, f.day, f.year = "short", "numeric", "numeric"
	case "short":
		f.month, f.day, f.year = "numeric", "numeric", "2-digit"
	}
	switch timeStyle {
	case "full", "long":
		f.hour, f.minute, f.second, f.zoneName = "numeric", "2-digit", "2-digit", "short"
	case "medium":
		f.hour, f.minute, f.second = "numeric", "2-digit", "2-digit"
	case "short":
		f.hour, f.minute = "numeric", "2-digit"
	}

	need := dateStyle == "" && timeStyle == ""
	if (required == "date" || required == "any") && f.hasDate() {
		need = false
	}
	if (required == "time" || required == "any") && f.hasTime() {
		need = false
	}
	if need && (defaults == "date" || defaults == "all") {
		f.year, f.month, f.day = "numeric", "numeric", "numeric"
	}
	if need && (defaults == "time" || defaults == "all") {
		f.hour, f.minute, f.second = "numeric", "numeric", "numeric"
	}
	return f
}

func (f *dateFormat) hasDate() bool {
	return f.weekday != "" || f.year != "" || f.month != "" || f.day != ""
}

func (f *dateFormat) hasTime() bool {
	return f.hour != "" || f.minute != "" || f.second != "" || f.fraction > 0
}

// parts writes t as en-US writes the format's components: "Nov 10, 2026",
// "11/10/2026", "Tuesday, November 10, 2026 at 5:32 PM", "5:32:25 PM UTC".
func (f *dateFormat) parts(t time.Time) []datePart {
	t = t.In(f.loc)
	var out []datePart
	add := func(kind, value string) { out = append(out, datePart{kind, value}) }
	lit := func(value string) { add("literal", value) }
	digits := func(style string, n int) string {
		if style == "2-digit" {
			return twoDigits(n)
		}
		return strconv.Itoa(n)
	}
	name := func(style, long string) string {
		switch style {
		case "long":
			return long
		case "narrow":
			return long[:1]
		}
		return long[:3]
	}

	year := strconv.Itoa(t.Year())
	if f.year == "2-digit" {
		year = twoDigits(t.Year() % 100)
	}
	named := f.month == "long" || f.month == "short" || f.month == "narrow"
	if f.weekday != "" {
		add("weekday", name(f.weekday, t.Weekday().String()))
		if f.year != "" || f.month != "" || f.day != "" {
			lit(", ")
		}
	}
	switch {
	case named:
		add("month", name(f.month, t.Month().String()))
		if f.day != "" {
			lit(" ")
			add("day", digits(f.day, t.Day()))
		}
		if f.year != "" {
			if f.day != "" {
				lit(", ")
			} else {
				lit(" ")
			}
			add("year", year)
		}
	case f.month != "":
		add("month", digits(f.month, int(t.Month())))
		if f.day != "" {
			lit("/")
			add("day", digits(f.day, t.Day()))
		}
		if f.year != "" {
			lit("/")
			add("year", year)
		}
	default:
		if f.day != "" {
			add("day", digits(f.day, t.Day()))
			if f.year != "" {
				lit(" ")
			}
		}
		if f.year != "" {
			add("year", year)
		}
	}

	if f.hasTime() {
		if f.hasDate() {
			if f.month == "long" {
				lit(" at ")
			} else {
				lit(", ")
			}
		}
		if f.hour != "" {
			switch {
			case !f.hour12:
				add("hour", twoDigits(t.Hour()))
			case t.Hour()%12 == 0:
				add("hour", digits(f.hour, 12))
			default:
				add("hour", digits(f.hour, t.Hour()%12))
			}
			if f.minute != "" {
				lit(":")
				add("minute", twoDigits(t.Minute()))
			}
			if f.second != "" {
				lit(":")
				add("second", twoDigits(t.Second()))
			}
		} else {
			if f.minute != "" {
				if f.second != "" {
					add("minute", twoDigits(t.Minute()))
					lit(":")
				} else {
					add("minute", digits(f.minute, t.Minute()))
				}
			}
			if f.second != "" {
				if f.minute != "" {
					add("second", twoDigits(t.Second()))
				} else {
					add("second", digits(f.second, t.Second()))
				}
			}
		}
		if f.fraction > 0 {
			if f.hour != "" || f.minute != "" || f.second != "" {
				lit(".")
			}
			ms := strconv.Itoa(1000 + t.Nanosecond()/int(time.Millisecond))[1:]
			add("fractionalSecond", ms[:f.fraction])
		}
		if f.hour != "" && f.hour12 {
			lit(" ")
			if t.Hour() < 12 {
				add("dayPeriod", "AM")
			} else {
				add("dayPeriod", "PM")
			}
		}
	}
	if f.zoneName != "" {
		switch {
		case f.hasTime():
			lit(" ")
		case f.hasDate():
			lit(", ")
		}
		add("timeZoneName", zoneLabel(t, f.zoneName))
	}
	return out
}

func (f *dateFormat) format(t time.Time) string {
	var sb strings.Builder
	for _, p := range f.parts(t) {
		sb.WriteString(p.value)
	}
	return sb.String()
}

func twoDigits(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

// zoneLabel names t's zone as en-US does for a timeZoneName: "UTC", the
// abbreviations of the United States' own zones, and for the rest of the
// world the offset, "GMT+1". The long names, "Central European Standard
// Time", are CLDR's and not here: they come out as the short ones.
func zoneLabel(t time.Time, style string) string {
	abbr, offset := t.Zone()
	sign := "+"
	if offset < 0 {
		sign, offset = "-", -offset
	}
	hours, minutes := offset/3600, offset%3600/60
	if style == "longOffset" {
		if offset == 0 {
			return "GMT"
		}
		return "GMT" + sign + twoDigits(hours) + ":" + twoDigits(minutes)
	}
	if style != "shortOffset" {
		if abbr == "UTC" {
			return "UTC"
		}
		if sign == "-" {
			switch abbr {
			case "EST", "EDT", "CST", "CDT", "MST", "MDT", "PST", "PDT", "AKST", "AKDT", "HST":
				return abbr
			}
		}
	}
	if offset == 0 {
		return "GMT"
	}
	label := "GMT" + sign + strconv.Itoa(hours)
	if minutes != 0 {
		label += ":" + twoDigits(minutes)
	}
	return label
}

// loadZone finds the zone a timeZone option names. A name that is spelled
// like a zone but that this machine has no data for is read as UTC rather
// than refused: a page that formats in its reader's zone gets a date, off
// by the zone's offset, where a RangeError would have stopped it.
func loadZone(name string) (*time.Location, string, bool) {
	switch strings.ToUpper(name) {
	case "UTC", "GMT", "ETC/UTC", "ETC/GMT", "ETC/UCT", "Z":
		return time.UTC, "UTC", true
	}
	if name == "Local" || !zoneNameSpelled(name) {
		return nil, "", false
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC, name, true
	}
	return loc, name, true
}

// zoneNameSpelled reports whether name has the shape of a zone's name in
// the time zone database: Europe/Madrid, America/Argentina/Buenos_Aires,
// Etc/GMT+1, or a lone word such as Japan.
func zoneNameSpelled(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") || strings.Contains(name, "//") {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		if !letter && !(c >= '0' && c <= '9') && !strings.ContainsRune("/_+-", rune(c)) {
			return false
		}
	}
	return true
}

// localZoneName is the name of the zone the clock is read in when a format
// names none: the one Date reads it in, the machine's. Go knows the zone's
// rules but not its name unless TZ gave it, so the name is read where the
// rules were, off /etc/localtime.
func localZoneName() string {
	if name := time.Local.String(); name != "Local" {
		return name
	}
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if _, name, ok := strings.Cut(target, "zoneinfo/"); ok && zoneNameSpelled(name) {
			return name
		}
	}
	_, offset := time.Now().Zone()
	if offset != 0 && offset%3600 == 0 {
		// The database's Etc zones count the other way: Etc/GMT-1 is an
		// hour ahead of UTC.
		if offset > 0 {
			return "Etc/GMT-" + strconv.Itoa(offset/3600)
		}
		return "Etc/GMT+" + strconv.Itoa(-offset/3600)
	}
	return "UTC"
}

// intlDateTimeFormat is the Intl.DateTimeFormat constructor.
func (b *binder) intlDateTimeFormat() func(jsvm.ConstructorCall) *jsvm.Object {
	return func(call jsvm.ConstructorCall) *jsvm.Object {
		locale := firstLocale(call.Argument(0))
		f := b.newDateFormat(call.Argument(1), "any", "date")
		o := call.This
		if o == nil {
			o = b.vm.NewObject()
		}
		// What is no moment, an invalid Date or a string, is written as
		// Date writes it, "Invalid Date", where the specification throws a
		// RangeError: this Intl is here so that a page gets through its
		// start, and one bad date in it should not be what stops it.
		parts := func(v jsvm.Value) []datePart {
			t, ok := b.toTime(v)
			if !ok {
				return []datePart{{"literal", "Invalid Date"}}
			}
			return f.parts(t)
		}
		text := func(v jsvm.Value) string {
			var sb strings.Builder
			for _, p := range parts(v) {
				sb.WriteString(p.value)
			}
			return sb.String()
		}
		o.Set("format", func(call jsvm.FunctionCall) jsvm.Value {
			return b.vm.ToValue(text(call.Argument(0)))
		})
		o.Set("formatToParts", func(call jsvm.FunctionCall) jsvm.Value {
			var out []interface{}
			for _, p := range parts(call.Argument(0)) {
				part := b.vm.NewObject()
				part.Set("type", p.kind)
				part.Set("value", p.value)
				out = append(out, part)
			}
			return b.vm.NewArray(out...)
		})
		o.Set("formatRange", func(call jsvm.FunctionCall) jsvm.Value {
			return b.vm.ToValue(text(call.Argument(0)) + " – " + text(call.Argument(1)))
		})
		extra := map[string]interface{}{"timeZone": f.zone}
		for key, value := range map[string]string{
			"weekday": f.weekday, "year": f.year, "month": f.month, "day": f.day,
			"hour": f.hour, "minute": f.minute, "second": f.second, "timeZoneName": f.zoneName,
		} {
			if value != "" {
				extra[key] = value
			}
		}
		if f.hour != "" {
			extra["hour12"] = f.hour12
			extra["hourCycle"] = "h23"
			if f.hour12 {
				extra["hourCycle"] = "h12"
			}
		}
		o.Set("resolvedOptions", b.resolvedOptions(locale, extra))
		return o
	}
}

// rangeError is a RangeError to throw.
func (b *binder) rangeError(message string) jsvm.Value {
	ctor, ok := jsvm.AssertConstructor(b.vm.Get("RangeError"))
	if !ok {
		return b.vm.NewTypeError(message)
	}
	o, err := ctor(nil, b.vm.ToValue(message))
	if err != nil {
		return b.vm.NewTypeError(message)
	}
	return o
}

// toTime is the moment a format is asked for: a Date, a number of
// milliseconds since the epoch, or with nothing given the page's now. It
// reports false for what is no moment, an invalid Date or NaN.
func (b *binder) toTime(v jsvm.Value) (time.Time, bool) {
	if v == nil || jsvm.IsUndefined(v) {
		return b.now(), true
	}
	ms := math.NaN()
	if obj, ok := v.(*jsvm.Object); ok {
		if fn, ok := jsvm.AssertFunction(obj.Get("getTime")); ok {
			if res, err := fn(obj); err == nil {
				ms = res.ToFloat()
			}
		}
	} else {
		ms = v.ToFloat()
	}
	if math.IsNaN(ms) || math.IsInf(ms, 0) {
		return time.Time{}, false
	}
	return time.UnixMilli(int64(ms)), true
}

// installDateLocale gives Date's toLocaleString, toLocaleDateString and
// toLocaleTimeString their two arguments (ECMA-402 §20.4): the VM's own take
// none, and write every date one way, so a page that asked for
// `toLocaleDateString("en", {month: "short", day: "numeric", year:
// "numeric"})` showed 11/10/2026 where it meant Nov 10, 2026.
func (b *binder) installDateLocale() {
	date, ok := b.vm.Get("Date").(*jsvm.Object)
	if !ok {
		return
	}
	proto, ok := date.Get("prototype").(*jsvm.Object)
	if !ok {
		return
	}
	getTime, ok := jsvm.AssertFunction(proto.Get("getTime"))
	if !ok {
		return
	}
	method := func(name, required, defaults string) {
		_ = proto.Set(name, func(call jsvm.FunctionCall) jsvm.Value {
			res, err := getTime(call.This)
			if err != nil {
				panic(b.vm.NewTypeError("Date.prototype." + name + " called on what is no Date"))
			}
			ms := res.ToFloat()
			if math.IsNaN(ms) {
				return b.vm.ToValue("Invalid Date")
			}
			f := b.newDateFormat(call.Argument(1), required, defaults)
			return b.vm.ToValue(f.format(time.UnixMilli(int64(ms))))
		})
	}
	method("toLocaleString", "any", "all")
	method("toLocaleDateString", "date", "date")
	method("toLocaleTimeString", "time", "time")
}
