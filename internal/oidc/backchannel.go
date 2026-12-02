package oidc

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"strings"
	"time"

	"github.com/Ulzuhan/tabup/internal/jsstr"
)

// OIDC Back-Channel Logout 1.0, as src/lib/backchannel.ts verifies it: the
// provider says a session of its own has ended, and every session of that
// person here ends too.
//
// Checked, in the order that matters: the RS256 signature against the
// provider's JWKS; issuer and audience; that it is a LOGOUT token and not a
// recycled id_token; that it is neither expired nor from the future. Only
// RS256: taking `alg` from the token itself is the classic JWT failure (with
// `none` the signature is optional, with HS256 the public key becomes the
// secret).

const (
	logoutEvent = "http://schemas.openid.net/event/backchannel-logout"
	// clockSkew is the margin for clocks that do not agree exactly (seconds).
	clockSkew = 120
	// replayTTL is how long a logout token's jti is remembered.
	replayTTL = 10 * time.Minute
	// jwksTTL is how long the provider's keys are trusted.
	jwksTTL = 10 * time.Minute
	// jwksTimeout is fixed in Node (10 s), not TABUP_OIDC_TIMEOUT.
	jwksTimeout = 10 * time.Second
)

// LogoutNotice is a verified logout token: whom to sign out.
type LogoutNotice struct {
	// Sub is the provider's subject, "" when the token named none (or an
	// empty one): then there is nobody to sign out here.
	Sub string
	Sid string
}

type keySet struct {
	url  string
	at   time.Time
	keys []any
}

// VerifyLogout is verificarCierre(jwt, cfg). It returns:
//
//   - a notice, for a token that passed every check (its jti is now spent);
//   - nil and no error, for a token not to be believed (answer 400);
//   - an error when the provider could not be asked (discovery, no
//     jwks_uri, the JWKS itself), which is ours and worth a retry (503).
//
// A header that is JSON `null` is also an error, because in Node reading
// `null.alg` threw and the route answered 503; kept so that both servers
// answer the same.
func (c *Client) VerifyLogout(ctx context.Context, token string) (*LogoutNotice, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, nil
	}
	header, ok := parseSegment(parts[0])
	if !ok {
		return nil, nil
	}
	payload, ok := parseSegment(parts[1])
	if !ok {
		return nil, nil
	}
	signature := decodeBase64URL(parts[2])
	signed := parts[0] + "." + parts[1]

	if header == nil {
		return nil, errors.New("TypeError: Cannot read properties of null (reading 'alg')")
	}
	h, _ := header.(map[string]any)
	if alg, _ := h["alg"].(string); alg != "RS256" {
		return nil, nil
	}
	if typ, present := h["typ"]; present {
		if s, _ := typ.(string); s != "logout+jwt" && s != "JWT" {
			return nil, nil
		}
	}

	e, err := c.Discover(ctx)
	if err != nil {
		return nil, err
	}
	if e.JWKS == "" {
		return nil, errors.New("el proveedor no anuncia jwks_uri")
	}
	keys, err := c.keys(ctx, e.JWKS)
	if err != nil {
		return nil, err
	}

	// With a `kid`, that key; without one, every key, which is what the
	// specification says and survives a key rotation.
	candidates := keys
	if kid, _ := h["kid"].(string); kid != "" {
		candidates = nil
		for _, k := range keys {
			if k == nil {
				// `null.kid` threw in Node.
				return nil, errors.New("TypeError: Cannot read properties of null (reading 'kid')")
			}
			if m, ok := k.(map[string]any); ok && m["kid"] == kid {
				candidates = append(candidates, k)
			}
		}
	}
	digest := sha256.Sum256([]byte(signed))
	valid := false
	for _, k := range candidates {
		if pub := rsaKey(k); pub != nil && rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], signature) == nil {
			valid = true
			break
		}
	}
	if !valid {
		return nil, nil
	}

	if payload == nil {
		return nil, errors.New("TypeError: Cannot read properties of null (reading 'iss')")
	}
	claims, _ := payload.(map[string]any)

	// Issuer: the public and the internal one, compared without trailing
	// slashes.
	iss := ""
	if s, ok := claims["iss"].(string); ok {
		iss = strings.TrimRight(s, "/")
	}
	knownIssuer := false
	for _, valid := range e.Issuers {
		if strings.TrimRight(valid, "/") == iss {
			knownIssuer = true
			break
		}
	}
	if !knownIssuer {
		return nil, nil
	}

	if !audienceIncludes(claims["aud"], c.cfg.ClientID) {
		return nil, nil
	}

	now := math.Floor(float64(c.now().UnixMilli()) / 1000)
	if exp, ok := claims["exp"].(float64); ok && exp+clockSkew < now {
		return nil, nil
	}
	// `iat` and `jti` are REQUIRED in a logout token (§2.4).
	iat, ok := claims["iat"].(float64)
	if !ok || iat-clockSkew > now {
		return nil, nil
	}
	jtiRaw, _ := claims["jti"].(string)
	jti := jsstr.Trim(jtiRaw)
	if jti == "" {
		return nil, nil
	}

	// A logout event, not some other token of the same issuer sent here.
	events, ok := claims["events"].(map[string]any)
	if !ok {
		return nil, nil
	}
	if _, ok := events[logoutEvent]; !ok {
		return nil, nil
	}
	// Forbidden by the specification: a nonce gives away an id_token in
	// disguise.
	if _, present := claims["nonce"]; present {
		return nil, nil
	}

	sub, _ := claims["sub"].(string)
	sid, _ := claims["sid"].(string)
	if sub == "" && sid == "" {
		return nil, nil
	}

	// Replay last, on purpose: only a jti that passed every other check is
	// remembered. Recording earlier would let anybody poison the cache with
	// invalid tokens and block the real logout when it came.
	if c.alreadySeen(jti) {
		return nil, nil
	}
	return &LogoutNotice{Sub: sub, Sid: sid}, nil
}

// alreadySeen is yaVisto(jti): true for a jti met in the last ten minutes;
// otherwise it is recorded. In memory, like Node: one process per service,
// and these tokens live seconds. The worst a restart does is accept the
// replay of a notice that already signed that person out.
func (c *Client) alreadySeen(jti string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	// Lazy cleanup, or the map grows for as long as the process lives.
	for k, expires := range c.seen {
		if !expires.After(now) {
			delete(c.seen, k)
		}
	}
	if _, ok := c.seen[jti]; ok {
		return true
	}
	c.seen[jti] = now.Add(replayTTL)
	return false
}

// keys is claves(url): the JWKS `keys` array, cached ten minutes per URL. A
// failure is an error (503), with no stale fallback, as in Node.
func (c *Client) keys(ctx context.Context, url string) ([]any, error) {
	c.mu.Lock()
	cached := c.jwks
	c.mu.Unlock()
	if cached != nil && cached.url == url && c.now().Sub(cached.at) < jwksTTL {
		return cached.keys, nil
	}
	doc, err := c.fetchJSON(ctx, url, jwksTimeout, "jwks")
	if err != nil {
		return nil, err
	}
	if doc == nil {
		return nil, errors.New("jwks: the document is null")
	}
	fields, _ := doc.(map[string]any)
	list, ok := fields["keys"].([]any)
	if !ok {
		list = []any{}
	}
	c.mu.Lock()
	c.jwks = &keySet{url: url, at: c.now(), keys: list}
	c.mu.Unlock()
	return list, nil
}

// ForgetJWKS is forgetJwks(). For tests.
func (c *Client) ForgetJWKS() {
	c.mu.Lock()
	c.jwks = nil
	c.mu.Unlock()
}

// rsaKey is createPublicKey({key: jwk, format: "jwk"}) for an RSA key; nil
// for anything that is not one.
func rsaKey(k any) *rsa.PublicKey {
	m, ok := k.(map[string]any)
	if !ok || m["kty"] != "RSA" {
		return nil
	}
	nRaw, ok1 := m["n"].(string)
	eRaw, ok2 := m["e"].(string)
	if !ok1 || !ok2 {
		return nil
	}
	n := new(big.Int).SetBytes(decodeBase64URL(nRaw))
	eBytes := decodeBase64URL(eRaw)
	if n.Sign() == 0 || len(eBytes) == 0 || len(eBytes) > 4 {
		return nil
	}
	e := 0
	for _, b := range eBytes {
		e = e<<8 | int(b)
	}
	if e < 2 {
		return nil
	}
	return &rsa.PublicKey{N: n, E: e}
}

// audienceIncludes is `(Array.isArray(aud) ? aud : [aud]).includes(clientId)`.
func audienceIncludes(aud any, clientID string) bool {
	switch v := aud.(type) {
	case string:
		return v == clientID
	case []any:
		for _, x := range v {
			if s, ok := x.(string); ok && s == clientID {
				return true
			}
		}
	}
	return false
}

// parseSegment is JSON.parse(Buffer.from(part, "base64url").toString()).
func parseSegment(part string) (any, bool) {
	var v any
	if err := json.Unmarshal([]byte(ValidUTF8(decodeBase64URL(part))), &v); err != nil {
		return nil, false
	}
	return v, true
}

// decodeBase64URL is Buffer.from(s, "base64url"), which is lenient: both
// alphabets are accepted, padding ends the data, and characters outside the
// alphabet (whitespace included) are skipped.
func decodeBase64URL(s string) []byte {
	out := make([]byte, 0, len(s)*3/4)
	var acc uint32
	bits := 0
	for i := 0; i < len(s); i++ {
		var v byte
		switch c := s[i]; {
		case c >= 'A' && c <= 'Z':
			v = c - 'A'
		case c >= 'a' && c <= 'z':
			v = c - 'a' + 26
		case c >= '0' && c <= '9':
			v = c - '0' + 52
		case c == '+' || c == '-':
			v = 62
		case c == '/' || c == '_':
			v = 63
		case c == '=':
			return out
		default:
			continue
		}
		acc = acc<<6 | uint32(v)
		bits += 6
		if bits >= 8 {
			bits -= 8
			out = append(out, byte(acc>>uint(bits)))
		}
	}
	return out
}
