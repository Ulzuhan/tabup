package httpapi

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

// JavaScript semantics the identity routes depend on: what `!value`,
// `String(value)`, JSON.stringify, encodeURIComponent and a response header
// did with the values those routes read.

// jsTruthy is `!!v` for a value decoded from JSON.
func jsTruthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case float64:
		return t != 0 && !math.IsNaN(t)
	case string:
		return t != ""
	default: // objects and arrays
		return true
	}
}

// jsStringOrEmpty is `String(v ?? "")` for a value decoded from JSON: a
// number as JavaScript prints it, `true`/`false`, "[object Object]", an
// array joined by commas.
func jsStringOrEmpty(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case bool:
		if t {
			return "true"
		}
		return "false"
	case float64:
		return jsNumberString(t)
	case []any:
		parts := make([]string, len(t))
		for i, x := range t {
			parts[i] = jsStringOrEmpty(x) // join() prints null as ""
		}
		return strings.Join(parts, ",")
	default:
		return "[object Object]"
	}
}

// jsNumberString is Number#toString() (ECMA-262 Number::toString).
func jsNumberString(f float64) string {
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
	sign := ""
	if f < 0 {
		sign, f = "-", -f
	}
	// Shortest round-tripping digits and their decimal exponent.
	mantissa, expPart, _ := strings.Cut(strconv.FormatFloat(f, 'e', -1, 64), "e")
	digits := strings.Replace(mantissa, ".", "", 1)
	exp, _ := strconv.Atoi(expPart)
	k, n := len(digits), exp+1
	switch {
	case k <= n && n <= 21:
		return sign + digits + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		return sign + digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		return sign + "0." + strings.Repeat("0", -n) + digits
	}
	e := n - 1
	esign := "+"
	if e < 0 {
		esign, e = "-", -e
	}
	out := digits[:1]
	if k > 1 {
		out += "." + digits[1:]
	}
	return sign + out + "e" + esign + strconv.Itoa(e)
}

// jsonStringify is JSON.stringify for a string: `"` and `\` escaped, the
// short escapes, other control characters as \u00xx, everything else
// (U+2028 and U+2029 included) as it is.
func jsonStringify(s string) string {
	const hex = "0123456789abcdef"
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if c < 0x20 {
				b.WriteString(`\u00`)
				b.WriteByte(hex[c>>4])
				b.WriteByte(hex[c&15])
			} else {
				b.WriteByte(c)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// encodeURIComponent is the JavaScript function: everything but
// A-Z a-z 0-9 - _ . ! ~ * ' ( ) is percent-encoded as UTF-8.
func encodeURIComponent(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' ||
			strings.IndexByte("-_.!~*'()", c) >= 0 {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&15])
	}
	return b.String()
}

// errByteString is what undici's Headers threw for a header value with a
// character above U+00FF.
var errByteString = errors.New("TypeError: Cannot convert argument to a ByteString")

// headerByteString is a header value as Node wrote it: Headers only takes
// ByteStrings (every character at most U+00FF, else TypeError) and Node
// writes them one byte per character (latin1).
func headerByteString(s string) (string, error) {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return s, nil
	}
	out := make([]byte, 0, len(s))
	for _, r := range s {
		if r > 0xff {
			return "", errByteString
		}
		out = append(out, byte(r))
	}
	return string(out), nil
}

// sqliteText is the text SQLite compares a TEXT column against when
// better-sqlite3 binds this JSON value: strings as they are, numbers as the
// REAL they are bound as (always with a "." or an exponent, so never a
// 32-hex id). Anything else could not be bound, and Node threw.
func sqliteText(v any) (string, error) {
	switch t := v.(type) {
	case string:
		return t, nil
	case float64:
		s := strconv.FormatFloat(t, 'g', 15, 64)
		if !strings.ContainsAny(s, ".eIN") {
			s += ".0"
		}
		return s, nil
	}
	return "", errCannotBind
}

// errCannotBind is better-sqlite3's refusal of a boolean, object or array.
var errCannotBind = errors.New("TypeError: SQLite3 can only bind numbers, strings, bigints, buffers, and null")
