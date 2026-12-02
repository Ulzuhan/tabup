// Package jsval reproduces the JavaScript conversions the integrations routes
// apply to request bodies and model output: String(v), parseInt, parseFloat,
// Number.prototype.toFixed, truthiness and `new Date(v)`.
//
// Values are what encoding/json decodes into `any` (nil for null, string,
// float64, bool, []any, map[string]any); an absent key is the caller's
// business (`undefined`), never passed here.
//
// String trimming and lengths live in internal/jsstr (core); this package
// only adds the conversions that core does not need.
package jsval

import (
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/Ulzuhan/tabup/internal/jsstr"
)

// String is String(v) for a JSON value: null is "null", arrays are joined
// with commas (null elements as ""), objects are "[object Object]".
func String(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case string:
		return t
	case bool:
		if t {
			return "true"
		}
		return "false"
	case float64:
		return NumberToString(t)
	case []any:
		parts := make([]string, len(t))
		for i, e := range t {
			if e != nil {
				parts[i] = String(e)
			}
		}
		return strings.Join(parts, ",")
	default:
		return "[object Object]"
	}
}

// Truthy is JavaScript truthiness for a JSON value.
func Truthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case float64:
		return t != 0 && !math.IsNaN(t)
	case string:
		return t != ""
	default:
		return true
	}
}

// NumberToString is Number.prototype.toString() (radix 10): the shortest
// digits that round-trip, written out up to 1e21 and in exponent form beyond,
// and down to 1e-7.
func NumberToString(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	case f == 0:
		return "0"
	case f < 0:
		return "-" + NumberToString(-f)
	}
	// "d.ddde±XX": the shortest round-tripping digits and the exponent.
	e := strconv.FormatFloat(f, 'e', -1, 64)
	mant, expPart, _ := strings.Cut(e, "e")
	digits := strings.Replace(mant, ".", "", 1)
	exp, _ := strconv.Atoi(expPart)
	k := len(digits)
	n := exp + 1
	switch {
	case k <= n && n <= 21:
		return digits + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		return digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		return "0." + strings.Repeat("0", -n) + digits
	}
	sign := "+"
	if n-1 < 0 {
		sign = "-"
	}
	abs := n - 1
	if abs < 0 {
		abs = -abs
	}
	if k == 1 {
		return digits + "e" + sign + strconv.Itoa(abs)
	}
	return digits[:1] + "." + digits[1:] + "e" + sign + strconv.Itoa(abs)
}

// ParseInt10 is parseInt(s, 10): leading whitespace skipped, an optional
// sign, then as many decimal digits as there are; NaN when there are none.
func ParseInt10(s string) float64 {
	s = strings.TrimLeftFunc(s, jsstr.IsSpace)
	neg := false
	if s != "" && (s[0] == '+' || s[0] == '-') {
		neg = s[0] == '-'
		s = s[1:]
	}
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	if end == 0 {
		return math.NaN()
	}
	f, _ := strconv.ParseFloat(s[:end], 64) // ±Inf on overflow, as JavaScript
	if neg {
		return -f
	}
	return f
}

// ParseFloat is parseFloat(s): the longest prefix (after leading whitespace)
// that is a decimal literal or Infinity; NaN when there is none.
func ParseFloat(s string) float64 {
	s = strings.TrimLeftFunc(s, jsstr.IsSpace)
	i := 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	if strings.HasPrefix(s[i:], "Infinity") {
		if s[0] == '-' {
			return math.Inf(-1)
		}
		return math.Inf(1)
	}
	digits := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		digits++
	}
	if i < len(s) && s[i] == '.' {
		j := i + 1
		frac := 0
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
			frac++
		}
		if digits > 0 || frac > 0 {
			i = j
			digits += frac
		}
	}
	if digits == 0 {
		return math.NaN()
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		k := j
		for k < len(s) && s[k] >= '0' && s[k] <= '9' {
			k++
		}
		if k > j {
			i = k
		}
	}
	f, err := strconv.ParseFloat(s[:i], 64)
	if err != nil {
		if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			return f
		}
		return math.NaN()
	}
	return f
}

// ToFixed is Number.prototype.toFixed(digits) for 0 <= digits <= 20: the
// exact binary value rounded half up (a tie goes to the larger magnitude),
// unlike strconv, which rounds ties to even. -0 prints without its sign; a
// negative that rounds to zero keeps it ("-0.00").
func ToFixed(f float64, digits int) string {
	if math.IsNaN(f) || math.IsInf(f, 0) || math.Abs(f) >= 1e21 {
		return NumberToString(f)
	}
	neg := f < 0
	x := new(big.Rat).SetFloat64(math.Abs(f))
	scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(digits)), nil)
	x.Mul(x, new(big.Rat).SetInt(scale))
	// floor(x + 1/2) = (2·num + den) / (2·den)
	num := new(big.Int).Mul(x.Num(), big.NewInt(2))
	num.Add(num, x.Denom())
	den := new(big.Int).Mul(x.Denom(), big.NewInt(2))
	n := new(big.Int).Quo(num, den)
	s := n.String()
	if digits > 0 {
		if len(s) <= digits {
			s = strings.Repeat("0", digits-len(s)+1) + s
		}
		s = s[:len(s)-digits] + "." + s[len(s)-digits:]
	}
	if neg {
		s = "-" + s
	}
	return s
}
