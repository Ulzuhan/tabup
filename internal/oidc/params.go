package oidc

import (
	"strings"
	"unicode/utf8"
)

// SearchParams is URLSearchParams: an ordered list of name/value pairs read
// and written as application/x-www-form-urlencoded (WHATWG URL standard).
//
// Not url.Values, on purpose. url.Values sorts its keys when encoding (the
// provider would see the parameters in another order than Node sent them),
// escapes `~` and `*` the other way round, and drops a pair whose escapes do
// not parse where URLSearchParams keeps the text as it came.
type SearchParams struct {
	pairs [][2]string
}

// ParseQuery parses a query string the way a URL's searchParams does (no
// leading "?" is expected or removed).
func ParseQuery(raw string) *SearchParams {
	p := &SearchParams{}
	for _, seq := range strings.Split(raw, "&") {
		if seq == "" {
			continue
		}
		name, value, _ := strings.Cut(seq, "=")
		p.pairs = append(p.pairs, [2]string{formDecode(name), formDecode(value)})
	}
	return p
}

// NewSearchParams is `new URLSearchParams(init)` for a string: a single
// leading "?" is dropped, then the rest is parsed.
func NewSearchParams(init string) *SearchParams {
	return ParseQuery(strings.TrimPrefix(init, "?"))
}

// Get is get(name): the first value, and whether there was one (null).
func (p *SearchParams) Get(name string) (string, bool) {
	for _, kv := range p.pairs {
		if kv[0] == name {
			return kv[1], true
		}
	}
	return "", false
}

// Set is set(name, value): replaces the first pair with that name and drops
// the others, or appends one.
func (p *SearchParams) Set(name, value string) {
	out := p.pairs[:0]
	found := false
	for _, kv := range p.pairs {
		if kv[0] != name {
			out = append(out, kv)
			continue
		}
		if !found {
			out = append(out, [2]string{name, value})
			found = true
		}
	}
	p.pairs = out
	if !found {
		p.pairs = append(p.pairs, [2]string{name, value})
	}
}

// Append is append(name, value).
func (p *SearchParams) Append(name, value string) {
	p.pairs = append(p.pairs, [2]string{name, value})
}

// Len is the number of pairs.
func (p *SearchParams) Len() int { return len(p.pairs) }

// String is toString(): the pairs serialised in order.
func (p *SearchParams) String() string {
	var b strings.Builder
	for i, kv := range p.pairs {
		if i > 0 {
			b.WriteByte('&')
		}
		formEncode(&b, kv[0])
		b.WriteByte('=')
		formEncode(&b, kv[1])
	}
	return b.String()
}

// formDecode is one name or value of the urlencoded parser: "+" is a space,
// then percent-decoding (a "%" not followed by two hex digits stays as it
// is), then UTF-8 decoding with U+FFFD for what does not decode.
func formDecode(s string) string {
	if !strings.ContainsAny(s, "+%") {
		return ValidUTF8([]byte(s))
	}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '+':
			out = append(out, ' ')
		case c == '%' && i+2 < len(s) && isHex(s[i+1]) && isHex(s[i+2]):
			out = append(out, unhex(s[i+1])<<4|unhex(s[i+2]))
			i += 2
		default:
			out = append(out, c)
		}
	}
	return ValidUTF8(out)
}

// formEncode is the urlencoded serialiser for one string: alphanumerics and
// `*-._` as they are, space as "+", every other byte as %XX.
func formEncode(b *strings.Builder, s string) {
	const hex = "0123456789ABCDEF"
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == ' ':
			b.WriteByte('+')
		case isAlnum(c) || c == '*' || c == '-' || c == '.' || c == '_':
			b.WriteByte(c)
		default:
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		}
	}
}

// ValidUTF8 decodes bytes as UTF-8 the way TextDecoder and
// Buffer#toString("utf8") do for the inputs that matter here: every byte that
// does not belong to a valid sequence becomes U+FFFD.
func ValidUTF8(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var out strings.Builder
	out.Grow(len(b) + 8)
	for len(b) > 0 {
		r, size := utf8.DecodeRune(b)
		out.WriteRune(r) // RuneError is U+FFFD
		b = b[size:]
	}
	return out.String()
}

func isAlnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func unhex(c byte) byte {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	default:
		return c - 'A' + 10
	}
}
