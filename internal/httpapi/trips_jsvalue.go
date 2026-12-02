package httpapi

// JavaScript semantics the trip routes lean on: truthiness, String(),
// Number(), `new Date(x).getTime()`, toFixed(2), toISOString() and the key
// order of an object parsed from JSON. The routes in src/app/api/trips/**
// take request bodies as untyped JSON and use these operations on whatever
// arrives, so a port that asked Go's questions instead would accept or refuse
// different requests.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/big"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Ulzuhan/tabup/internal/jsstr"
	"github.com/Ulzuhan/tabup/internal/store"
)

// tripTruthy is JavaScript's ToBoolean for a value decoded from JSON.
func tripTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0 && !math.IsNaN(x)
	case string:
		return x != ""
	default: // objects and arrays
		return true
	}
}

// tripNumberString is Number.prototype.toString() (radix 10).
func tripNumberString(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	case f == 0:
		return "0"
	}
	if a := math.Abs(f); a < 1e-6 || a >= 1e21 {
		s := strconv.FormatFloat(f, 'e', -1, 64)
		// Go writes e-07 and e+21; JavaScript e-7 and e+21.
		if i := strings.IndexByte(s, 'e'); i >= 0 {
			mant, exp := s[:i], s[i+1:]
			sign := exp[:1]
			digits := strings.TrimLeft(exp[1:], "0")
			if digits == "" {
				digits = "0"
			}
			s = mant + "e" + sign + digits
		}
		return s
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// tripString is String(v) for a value decoded from JSON.
func tripString(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		return tripNumberString(x)
	case string:
		return x
	case []any:
		// Array.prototype.join(","): null and undefined become "".
		parts := make([]string, len(x))
		for i, e := range x {
			if e != nil {
				parts[i] = tripString(e)
			}
		}
		return strings.Join(parts, ",")
	default:
		return "[object Object]"
	}
}

// tripNumber is Number(v) for a value decoded from JSON.
func tripNumber(v any) float64 {
	switch x := v.(type) {
	case nil:
		return 0
	case bool:
		if x {
			return 1
		}
		return 0
	case float64:
		return x
	case string:
		return jsstr.Number(x)
	case []any:
		return jsstr.Number(tripString(x))
	default:
		return math.NaN()
	}
}

// tripParseAmount is parseAmount() of src/lib/amount.ts: a number, or a string
// that is a whole number with a decimal comma or point; positive, at most a
// billion.
func tripParseAmount(raw any) (float64, bool) {
	var n float64
	switch x := raw.(type) {
	case float64:
		n = x
	case string:
		// .replace(",", ".") replaces the first comma only.
		n = jsstr.Number(strings.Replace(jsstr.Trim(x), ",", ".", 1))
	default:
		return 0, false
	}
	if !jsstr.IsFinite(n) || n <= 0 || n > 1e9 {
		return 0, false
	}
	return n, true
}

// tripIsString is `v === s`: v is that very string.
func tripIsString(v any, s string) bool {
	got, ok := v.(string)
	return ok && got == s
}

// ─── Dates ───────────────────────────────────────────────────────────

// tripTimeClip is TimeClip: NaN outside ±8.64e15 ms, otherwise truncated.
func tripTimeClip(t float64) (int64, bool) {
	if !jsstr.IsFinite(t) || math.Abs(t) > 8.64e15 {
		return 0, false
	}
	return int64(math.Trunc(t)), true
}

// tripDateTime is `new Date(v).getTime()`: ok=false where that is NaN.
func tripDateTime(v any) (int64, bool) {
	switch x := v.(type) {
	case nil:
		return 0, true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case float64:
		return tripTimeClip(x)
	case string:
		return tripParseDate(x)
	default: // objects and arrays go through ToPrimitive, i.e. toString()
		return tripParseDate(tripString(x))
	}
}

var tripISODateRE = regexp.MustCompile(`^([+-]\d{6}|\d{4})(?:-(\d{2})(?:-(\d{2}))?)?` +
	`(?:[Tt](\d{2}):(\d{2})(?::(\d{2})(?:\.(\d+))?)?([Zz]|[+-]\d{2}:\d{2})?)?$`)

var tripLegacyDateRE = regexp.MustCompile(`^(\d{4})[-/](\d{1,2})[-/](\d{1,2})(?:[ Tt]+(\d{1,2}):(\d{2})(?::(\d{2}))?)?$`)

// tripLegacyLayouts are the textual forms worth accepting from V8's legacy date
// parser; anything more exotic is reported as invalid.
var tripLegacyLayouts = []struct {
	layout string
	local  bool
}{
	{"Mon, 02 Jan 2006 15:04:05 MST", false},
	{"Mon, 2 Jan 2006 15:04:05 MST", false},
	{"Mon, 02 Jan 2006 15:04:05 -0700", false},
	{"Mon Jan 02 2006 15:04:05 GMT-0700", false},
	{"January 2, 2006", true},
	{"January 2, 2006 15:04:05", true},
	{"Jan 2, 2006", true},
	{"Jan 2 2006", true},
	{"2 January 2006", true},
	{"2 Jan 2006", true},
}

// tripParseDate is Date.parse for the forms a client sends: the ECMAScript
// date-time format (date-only means UTC, a time without an offset means local
// time), and the common legacy forms V8 also accepts (local time).
func tripParseDate(s string) (int64, bool) {
	if m := tripISODateRE.FindStringSubmatch(s); m != nil {
		if m[1] == "-000000" {
			return 0, false
		}
		year, _ := strconv.Atoi(m[1])
		month, day := 1, 1
		if m[2] != "" {
			month, _ = strconv.Atoi(m[2])
		}
		if m[3] != "" {
			day, _ = strconv.Atoi(m[3])
		}
		hour, minute, second, ms := 0, 0, 0, 0
		hasTime := m[4] != ""
		if hasTime {
			hour, _ = strconv.Atoi(m[4])
			minute, _ = strconv.Atoi(m[5])
			if m[6] != "" {
				second, _ = strconv.Atoi(m[6])
			}
			if m[7] != "" {
				frac := (m[7] + "00")[:3]
				ms, _ = strconv.Atoi(frac)
			}
		}
		if month < 1 || month > 12 || day < 1 || day > 31 || hour > 24 || minute > 59 || second > 59 ||
			(hour == 24 && (minute != 0 || second != 0 || ms != 0)) {
			return 0, false
		}
		loc := time.UTC
		offset := 0
		switch tz := m[8]; {
		case !hasTime:
		case tz == "":
			loc = time.Local
		case tz == "Z" || tz == "z":
		default:
			oh, _ := strconv.Atoi(tz[1:3])
			om, _ := strconv.Atoi(tz[4:6])
			if oh > 23 || om > 59 {
				return 0, false
			}
			offset = (oh*60 + om) * 60 * 1000
			if tz[0] == '-' {
				offset = -offset
			}
		}
		t := time.Date(year, time.Month(month), day, hour, minute, second, ms*int(time.Millisecond), loc)
		return tripTimeClip(float64(t.UnixMilli() - int64(offset)))
	}

	trimmed := jsstr.Trim(s)
	if m := tripLegacyDateRE.FindStringSubmatch(trimmed); m != nil {
		year, _ := strconv.Atoi(m[1])
		month, _ := strconv.Atoi(m[2])
		day, _ := strconv.Atoi(m[3])
		hour, minute, second := 0, 0, 0
		if m[4] != "" {
			hour, _ = strconv.Atoi(m[4])
			minute, _ = strconv.Atoi(m[5])
			if m[6] != "" {
				second, _ = strconv.Atoi(m[6])
			}
		}
		if month < 1 || month > 12 || day < 1 || day > 31 || hour > 24 || minute > 59 || second > 59 {
			return 0, false
		}
		t := time.Date(year, time.Month(month), day, hour, minute, second, 0, time.Local)
		return tripTimeClip(float64(t.UnixMilli()))
	}
	for _, l := range tripLegacyLayouts {
		loc := time.UTC
		if l.local {
			loc = time.Local
		}
		if t, err := time.ParseInLocation(l.layout, trimmed, loc); err == nil {
			return tripTimeClip(float64(t.UnixMilli()))
		}
	}
	return 0, false
}

// tripISOString is Date.prototype.toISOString().
func tripISOString(ms int64) string {
	t := time.UnixMilli(ms).UTC()
	year := t.Year()
	var y string
	switch {
	case year >= 0 && year <= 9999:
		y = fmt.Sprintf("%04d", year)
	case year < 0:
		y = fmt.Sprintf("-%06d", -year)
	default:
		y = fmt.Sprintf("+%06d", year)
	}
	return y + t.Format("-01-02T15:04:05.000Z")
}

// tripISODay is `new Date(ms).toISOString().split("T")[0]`.
func tripISODay(ms int64) string {
	s := tripISOString(ms)
	day, _, _ := strings.Cut(s, "T")
	return day
}

// tripToFixed2 is Number.prototype.toFixed(2): the exact binary value rounded
// half away from zero (strconv rounds exact halves to even: 0.125 → "0.12",
// where JavaScript says "0.13").
func tripToFixed2(x float64) string {
	if math.IsNaN(x) {
		return "NaN"
	}
	if math.Abs(x) >= 1e21 {
		return tripNumberString(x)
	}
	neg := x < 0
	if neg {
		x = -x
	}
	v := new(big.Float).SetPrec(256).SetFloat64(x)
	v.Mul(v, big.NewFloat(100).SetPrec(256))
	v.Add(v, big.NewFloat(0.5).SetPrec(256))
	n, _ := v.Int(nil) // truncates towards zero: floor for a positive value
	digits := n.String()
	for len(digits) < 3 {
		digits = "0" + digits
	}
	out := digits[:len(digits)-2] + "." + digits[len(digits)-2:]
	if neg {
		out = "-" + out
	}
	return out
}

// ─── Bodies ──────────────────────────────────────────────────────────

type tripFailingReader struct{ err error }

func (f tripFailingReader) Read([]byte) (int, error) { return 0, f.err }

// bufferBody reads the request body up front (so that the trip lock is never
// held while a slow client sends it) and puts it back for jsonBody. It
// returns the bytes for the few rules that need the body's key order.
func tripBufferBody(r *http.Request) []byte {
	if r.Body == nil {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBody+1))
	if err != nil {
		r.Body = io.NopCloser(tripFailingReader{err})
		return nil
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	return raw
}

// objectKeys returns, in JavaScript's order, the keys of the object found
// under `field` in a JSON body (nil when it is not an object). JSON.parse
// keeps a key where it first appeared and the value of its last occurrence,
// and a repeated `field` replaces the whole object.
func tripObjectKeys(raw []byte, field string) []string {
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil
	}
	var keys []string
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil
		}
		key, _ := tok.(string)
		if key != field {
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return nil
			}
			continue
		}
		keys = nil
		var inner json.RawMessage
		if err := dec.Decode(&inner); err != nil {
			return nil
		}
		innerDec := json.NewDecoder(bytes.NewReader(inner))
		if tok, err := innerDec.Token(); err != nil || tok != json.Delim('{') {
			continue
		}
		seen := map[string]bool{}
		for innerDec.More() {
			tok, err := innerDec.Token()
			if err != nil {
				return nil
			}
			k, _ := tok.(string)
			if !seen[k] {
				seen[k] = true
				keys = append(keys, k)
			}
			var skip json.RawMessage
			if err := innerDec.Decode(&skip); err != nil {
				return nil
			}
		}
	}
	return store.JSPropertyOrder(keys)
}

// jsTypeError stands for the TypeError the TypeScript threw (and the route
// caught as save_failed) on a body of an unexpected shape. Its message is
// V8's, as error_log stored it; the minified build may have named the
// variable differently.
type tripTypeError string

func (e tripTypeError) Error() string { return string(e) }
