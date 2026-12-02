package jsstr

import "testing"

func TestLen(t *testing.T) {
	cases := map[string]int{"": 0, "abc": 3, "ñ": 1, "🦊": 2, "🏖️": 3, "a🦊b": 4}
	for in, want := range cases {
		if got := Len(in); got != want {
			t.Errorf("Len(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestTrim(t *testing.T) {
	cases := map[string]string{
		"  a  ":           "a",
		"\ufeffa\u2028":   "a",
		"\u0085a\u0085":   "\u0085a\u0085", // NEL is not JS whitespace
		"\u00a0\u3000x\t": "x",
	}
	for in, want := range cases {
		if got := Trim(in); got != want {
			t.Errorf("Trim(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSlice(t *testing.T) {
	if got := Slice("abcdef", 3); got != "abc" {
		t.Errorf("got %q", got)
	}
	if got := Slice("ab🦊", 3); got != "ab\uFFFD" {
		t.Errorf("split pair: got %q", got)
	}
	if got := Slice("ab🦊", 4); got != "ab🦊" {
		t.Errorf("whole pair: got %q", got)
	}
	if got := Slice("ab", 10); got != "ab" {
		t.Errorf("short: got %q", got)
	}
}

func TestLower(t *testing.T) {
	cases := map[string]string{
		"ANA@EXAMPLE.COM": "ana@example.com",
		"İ":               "i\u0307",
		"ΟΔΟΣ":            "\u03bf\u03b4\u03bf\u03c2",
		"ΟΔΟΣ ΟΔΟΣ":       "\u03bf\u03b4\u03bf\u03c2 \u03bf\u03b4\u03bf\u03c2",
		"Σ":               "σ",
	}
	for in, want := range cases {
		if got := Lower(in); got != want {
			t.Errorf("Lower(%q) = %q, want %q", in, got, want)
		}
	}
}
