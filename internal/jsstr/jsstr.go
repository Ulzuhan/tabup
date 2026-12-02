// Package jsstr reproduces the few JavaScript string operations whose results
// the API depends on, where Go's nearest equivalent answers differently.
//
// The validation rules of the Node server are written in terms of JavaScript
// strings: `name.length > 80` counts UTF-16 code units, `.trim()` removes a
// slightly different set of characters from strings.TrimSpace, and
// `.slice(0, 80)` cuts by code units. A port that used runes or bytes would
// accept or refuse different inputs than the server it replaces, so these are
// used wherever the TypeScript used the JavaScript operation.
package jsstr

import (
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// IsSpace is the set String.prototype.trim and the regexp class \s remove:
// WhiteSpace (TAB, VT, FF, SP, NBSP, ZWNBSP and every Zs) plus LineTerminator
// (LF, CR, LS, PS). Unlike unicode.IsSpace it includes U+FEFF and excludes
// U+0085.
func IsSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0x00A0, 0xFEFF, 0x2028, 0x2029:
		return true
	}
	return unicode.Is(unicode.Zs, r)
}

// Trim is String.prototype.trim.
func Trim(s string) string { return strings.TrimFunc(s, IsSpace) }

// Len is String.prototype.length: the number of UTF-16 code units.
func Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// Slice is String.prototype.slice(0, end) for a non-negative end.
//
// When the cut falls between the two halves of a surrogate pair, JavaScript
// keeps a lone high surrogate, and writing that string to SQLite through
// better-sqlite3 stores U+FFFD in its place. That is what this returns too, so
// the bytes written are the same.
func Slice(s string, end int) string {
	if end <= 0 {
		return ""
	}
	n := 0
	for i, r := range s {
		w := 1
		if r >= 0x10000 {
			w = 2
		}
		if n+w > end {
			if n < end { // half of a pair fits
				return s[:i] + string(utf8.RuneError)
			}
			return s[:i]
		}
		n += w
	}
	return s
}

// Lower is String.prototype.toLowerCase for the cases where it differs from
// strings.ToLower: U+0130 (İ) becomes "i̇" (two code points), and a capital
// sigma at the end of a word becomes the final form ς.
func Lower(s string) string {
	if !strings.ContainsRune(s, 0x130) && !strings.ContainsRune(s, 0x3A3) {
		return strings.ToLower(s)
	}
	runes := []rune(s)
	var b strings.Builder
	for i, r := range runes {
		switch r {
		case 0x130:
			b.WriteString("i̇")
		case 0x3A3:
			if finalSigma(runes, i) {
				b.WriteRune(0x3C2)
			} else {
				b.WriteRune(0x3C3)
			}
		default:
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

// finalSigma is the Final_Sigma condition of SpecialCasing.txt, simplified to
// letters: preceded by a cased letter and not followed by one.
func finalSigma(runes []rune, i int) bool {
	before := false
	for j := i - 1; j >= 0; j-- {
		if unicode.Is(unicode.Mn, runes[j]) {
			continue
		}
		before = unicode.IsLetter(runes[j])
		break
	}
	if !before {
		return false
	}
	for j := i + 1; j < len(runes); j++ {
		if unicode.Is(unicode.Mn, runes[j]) {
			continue
		}
		return !unicode.IsLetter(runes[j])
	}
	return true
}

// Units returns s as UTF-16 code units, for the rare rule that has to look at
// them one by one.
func Units(s string) []uint16 { return utf16.Encode([]rune(s)) }
