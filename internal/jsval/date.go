package jsval

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Ulzuhan/tabup/internal/jsstr"
)

// maxTime is the largest |time value| a JavaScript Date holds (±100 000 000
// days around the epoch).
const maxTime = 8.64e15

// Date is `new Date(v).getTime()` for a JSON value, with ok=false where that
// is NaN (an Invalid Date).
//
// Numbers are milliseconds (truncated, as TimeClip does); booleans and null
// are their Number(); arrays and objects go through their string form. A
// string is read the way V8 reads it:
//
//   - the ECMAScript format, `YYYY[-MM[-DD]][THH:mm[:ss[.sss]]][Z|±HH:mm]`
//     with a six-digit signed year allowed, `t`, `z` and a space accepted as
//     V8 does, and `±HHmm` offsets. A date alone is UTC; a date with a time
//     and no offset is local time. A day up to 31 rolls over into the next
//     month (V8 takes "2025-02-30" as the 2nd of March).
//   - V8's free-form fallback, only for the plain numeric shapes people type:
//     `Y-M-D`, `Y/M/D` and `M/D/Y`, optionally with ` HH:mm[:ss]`, in local
//     time, surrounding whitespace allowed. Free text such as "Jan 1 2025",
//     which V8 also guesses at, is not understood here.
func Date(v any) (ms float64, ok bool) {
	switch t := v.(type) {
	case nil:
		return 0, true
	case bool:
		if t {
			return 1, true
		}
		return 0, true
	case float64:
		return timeClip(t)
	case string:
		return ParseDate(t)
	default:
		return ParseDate(String(v))
	}
}

func timeClip(t float64) (float64, bool) {
	if math.IsNaN(t) || math.IsInf(t, 0) || math.Abs(t) > maxTime {
		return 0, false
	}
	return math.Trunc(t) + 0, true
}

var (
	isoDate = regexp.MustCompile(`^([+-]\d{6}|\d{4})(?:-(\d{2})(?:-(\d{2}))?)?` +
		`(?:[Tt ](\d{2}):(\d{2})(?::(\d{2})(?:\.(\d+))?)?)?` +
		`([Zz]|[+-]\d{2}:?\d{2})?$`)
	legacyYMD = regexp.MustCompile(`^(\d{4})[-/](\d{1,2})[-/](\d{1,2})(?: +(\d{1,2}):(\d{2})(?::(\d{2}))?)?$`)
	legacyMDY = regexp.MustCompile(`^(\d{1,2})/(\d{1,2})/(\d{4})(?: +(\d{1,2}):(\d{2})(?::(\d{2}))?)?$`)
)

// ParseDate is Date.parse(s), within the limits described on Date.
func ParseDate(s string) (float64, bool) {
	if m := isoDate.FindStringSubmatch(s); m != nil {
		return parseISO(m)
	}
	t := jsstr.Trim(s)
	if m := legacyYMD.FindStringSubmatch(t); m != nil {
		return legacyLocal(m[1], m[2], m[3], m[4], m[5], m[6])
	}
	if m := legacyMDY.FindStringSubmatch(t); m != nil {
		return legacyLocal(m[3], m[1], m[2], m[4], m[5], m[6])
	}
	return 0, false
}

func atoi(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return -1
	}
	return n
}

func parseISO(m []string) (float64, bool) {
	if m[1] == "-000000" {
		return 0, false
	}
	year := atoi(m[1], 0)
	month := atoi(m[2], 1)
	day := atoi(m[3], 1)
	hasTime := m[4] != ""
	hour, minute, second := atoi(m[4], 0), atoi(m[5], 0), atoi(m[6], 0)
	milli := 0
	if m[7] != "" {
		frac := (m[7] + "00")[:3]
		milli = atoi(frac, 0)
	}
	if month < 1 || month > 12 || day < 1 || day > 31 || minute > 59 || second > 59 {
		return 0, false
	}
	if hour > 24 || (hour == 24 && (minute != 0 || second != 0 || milli != 0)) {
		return 0, false
	}
	loc := time.UTC
	offset := 0
	switch zone := m[8]; {
	case zone == "Z" || zone == "z":
	case zone != "":
		digits := strings.ReplaceAll(zone[1:], ":", "")
		oh, om := atoi(digits[:2], 0), atoi(digits[2:], 0)
		if oh > 23 || om > 59 {
			return 0, false
		}
		offset = (oh*60 + om) * 60_000
		if zone[0] == '+' {
			offset = -offset
		}
	case hasTime:
		loc = time.Local
	}
	ms := float64(time.Date(year, time.Month(month), day, hour, minute, second, milli*1e6, loc).UnixMilli() + int64(offset))
	return timeClip(ms)
}

func legacyLocal(y, mo, d, h, mi, s string) (float64, bool) {
	year, month, day := atoi(y, 0), atoi(mo, 1), atoi(d, 1)
	hour, minute, second := atoi(h, 0), atoi(mi, 0), atoi(s, 0)
	if month < 1 || month > 12 || day < 1 || day > 31 || hour > 24 || minute > 59 || second > 59 {
		return 0, false
	}
	ms := float64(time.Date(year, time.Month(month), day, hour, minute, second, 0, time.Local).UnixMilli())
	return timeClip(ms)
}

// ISODay is `new Date(ms).toISOString().split("T")[0]`: the UTC calendar day,
// with a signed six-digit year outside 0000–9999. ok=false where
// toISOString() would throw (NaN or beyond the Date range).
func ISODay(ms float64) (string, bool) {
	if math.IsNaN(ms) || math.Abs(ms) > maxTime {
		return "", false
	}
	t := time.UnixMilli(int64(ms)).UTC()
	return yearString(t.Year()) + t.Format("-01-02"), true
}

// LocalISODay is isoDay() of src/lib/rates.ts: the local calendar day of ms,
// as `new Date(ms - offset).toISOString().slice(0, 10)` prints it. Outside
// 0000–9999 that slice cuts a signed year short ("+010000-01"), and so does
// this.
func LocalISODay(ms int64) string {
	t := time.UnixMilli(ms).In(time.Local)
	full := yearString(t.Year()) + t.Format("-01-02")
	if len(full) > 10 {
		return full[:10]
	}
	return full
}

func yearString(y int) string {
	switch {
	case y >= 0 && y <= 9999:
		return leftPad(strconv.Itoa(y), 4)
	case y < 0:
		return "-" + leftPad(strconv.Itoa(-y), 6)
	default:
		return "+" + leftPad(strconv.Itoa(y), 6)
	}
}

func leftPad(s string, n int) string {
	if len(s) >= n {
		return s
	}
	return strings.Repeat("0", n-len(s)) + s
}
