package jsstr

import (
	"math"
	"strconv"
	"strings"
)

// Number is JavaScript's Number(string): what the Node server applies to every
// numeric environment variable. The rules that matter in practice:
//
//   - surrounding whitespace is ignored, and an empty string is 0;
//   - decimal and exponent forms parse ("1.5", "1e3");
//   - 0x / 0o / 0b integer prefixes parse;
//   - "Infinity" (exactly that spelling, optionally signed) is infinite;
//   - anything else is NaN.
func Number(s string) float64 {
	s = Trim(s)
	if s == "" {
		return 0
	}
	switch s {
	case "Infinity", "+Infinity":
		return math.Inf(1)
	case "-Infinity":
		return math.Inf(-1)
	}
	if len(s) > 2 && s[0] == '0' {
		base := 0
		switch s[1] {
		case 'x', 'X':
			base = 16
		case 'o', 'O':
			base = 8
		case 'b', 'B':
			base = 2
		}
		if base != 0 {
			digits := s[2:]
			if strings.ContainsAny(digits, "_+-") {
				return math.NaN()
			}
			n, err := strconv.ParseUint(digits, base, 64)
			if err != nil {
				return math.NaN()
			}
			return float64(n)
		}
	}
	// strconv accepts spellings JavaScript does not: underscores, hex floats,
	// "inf" and "nan" in any case.
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r == '.' || r == 'e' || r == 'E' || r == '+' || r == '-') {
			return math.NaN()
		}
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			return f // ±Inf or 0, as JavaScript rounds
		}
		return math.NaN()
	}
	return f
}

// IsFinite is Number.isFinite.
func IsFinite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }

// IsInteger is Number.isInteger.
func IsInteger(f float64) bool { return IsFinite(f) && f == math.Trunc(f) }
