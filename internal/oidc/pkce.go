package oidc

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"
)

// NewVerifier is newVerifier(): 32 random bytes in base64url (43 characters).
// The callback also uses one as the anti-CSRF `state`.
func NewVerifier() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Sprintf("crypto/rand: %v", err))
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// ChallengeFor is challengeFor(verifier): the S256 code challenge,
// base64url(sha256(verifier)) without padding.
func ChallengeFor(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// SafeNext is safeNext(raw): a path inside this application to land on after
// signing in, or "/".
//
// Control characters are removed BEFORE deciding, because the browser drops
// them when it resolves the URL; checking the dirty string would be checking
// a different URL from the one that gets followed. "//" and "/\" are refused
// because browsers read a backslash as a slash: both are a protocol-relative
// URL to somebody else's domain.
func SafeNext(raw string) string {
	if raw == "" {
		return "/"
	}
	clean := strings.Map(func(r rune) rune {
		if r <= 0x1f || r == 0x7f {
			return -1
		}
		return r
	}, raw)
	if !strings.HasPrefix(clean, "/") {
		return "/"
	}
	if strings.HasPrefix(clean, "//") || strings.HasPrefix(clean, `/\`) {
		return "/"
	}
	return clean
}
