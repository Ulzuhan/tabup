package oidc

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ulzuhan/tabup/internal/config"
)

// ─── A provider that signs for real ─────────────────────────────────────

var (
	keyOnce  sync.Once
	testKey  *rsa.PrivateKey
	otherKey *rsa.PrivateKey
)

func keys(t *testing.T) (*rsa.PrivateKey, *rsa.PrivateKey) {
	t.Helper()
	keyOnce.Do(func() {
		var err error
		if testKey, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
			panic(err)
		}
		if otherKey, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
			panic(err)
		}
	})
	return testKey, otherKey
}

const (
	testKID      = "test-key"
	testClientID = "tabup-tests"
	issuerPath   = "/application/o/tabup"
)

type fakeIdP struct {
	*httptest.Server
	discoveryHits atomic.Int64
	jwksHits      atomic.Int64
	// failDiscovery makes discovery answer 500 (or garbage when "garbage").
	failDiscovery atomic.Value // string
	// doc overrides fields of the discovery document.
	doc map[string]any
	// userinfo is what /userinfo returns.
	userinfo map[string]any
	// lastTokenForm is the body the token endpoint received.
	lastTokenForm atomic.Value // string
}

func newFakeIdP(t *testing.T) *fakeIdP {
	t.Helper()
	key, _ := keys(t)
	idp := &fakeIdP{userinfo: map[string]any{"sub": "sub-1", "email": "Ana@Example.com", "name": "Ana"}}
	idp.failDiscovery.Store("")
	idp.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		issuer := idp.URL + issuerPath
		switch {
		case strings.HasSuffix(r.URL.Path, "/.well-known/openid-configuration"):
			idp.discoveryHits.Add(1)
			switch idp.failDiscovery.Load().(string) {
			case "500":
				w.WriteHeader(500)
				return
			case "garbage":
				_, _ = w.Write([]byte("<html>"))
				return
			case "incomplete":
				_ = json.NewEncoder(w).Encode(map[string]any{"issuer": issuer})
				return
			}
			doc := map[string]any{
				"issuer":                 issuer,
				"authorization_endpoint": issuer + "/authorize?prompt=login",
				"token_endpoint":         issuer + "/token",
				"userinfo_endpoint":      issuer + "/userinfo",
				"end_session_endpoint":   issuer + "/end-session/",
				"jwks_uri":               issuer + "/jwks",
			}
			merge(doc, idp.doc)
			_ = json.NewEncoder(w).Encode(doc)
		case strings.HasSuffix(r.URL.Path, "/jwks"):
			idp.jwksHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{
				map[string]any{"kty": "EC", "kid": "ec", "crv": "P-256"},
				jwkOf(&key.PublicKey, testKID),
			}})
		case strings.HasSuffix(r.URL.Path, "/token"):
			_ = r.ParseForm()
			body, _ := url.QueryUnescape(r.PostForm.Encode())
			idp.lastTokenForm.Store(body)
			if r.PostForm.Get("code") != "good-code" {
				w.WriteHeader(400)
				_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at-1", "token_type": "Bearer"})
		case strings.HasSuffix(r.URL.Path, "/userinfo"):
			if r.Header.Get("Authorization") != "Bearer at-1" {
				w.WriteHeader(401)
				return
			}
			_ = json.NewEncoder(w).Encode(idp.userinfo)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(idp.Close)
	return idp
}

func jwkOf(pub *rsa.PublicKey, kid string) map[string]any {
	return map[string]any{
		"kty": "RSA", "kid": kid, "alg": "RS256", "use": "sig",
		"n": base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
		"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes()),
	}
}

func (idp *fakeIdP) config() *config.OIDC {
	return &config.OIDC{
		Issuer:         idp.URL + issuerPath,
		PublicOrigin:   idp.URL,
		InternalOrigin: idp.URL,
		ClientID:       testClientID,
		ClientSecret:   "secret",
		RedirectURI:    "https://tabup.example/api/auth/callback",
	}
}

func (idp *fakeIdP) client() *Client { return NewClient(idp.config(), 5*time.Second) }

// ─── PKCE and the landing path ──────────────────────────────────────────

func TestPKCE(t *testing.T) {
	// RFC 7636, appendix B.
	if got := ChallengeFor("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"); got != "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM" {
		t.Fatalf("challenge = %q", got)
	}
	a, b := NewVerifier(), NewVerifier()
	if len(a) != 43 || a == b {
		t.Fatalf("verifiers %q %q", a, b)
	}
	if _, err := base64.RawURLEncoding.DecodeString(a); err != nil {
		t.Fatalf("not base64url: %v", err)
	}
}

func TestSafeNext(t *testing.T) {
	for raw, want := range map[string]string{
		"":                 "/",
		"/":                "/",
		"/trip/abc?x=1#y":  "/trip/abc?x=1#y",
		"https://evil.com": "/",
		"//evil.com":       "/",
		`/\evil.com`:       "/",
		"/\t/evil.com":     "/",
		"/\x00\\evil.com":  "/",
		"/a\nb\x7fc":       "/abc",
		"\x01/settings":    "/settings",
		"evil.com/":        "/",
		"/join/tok en":     "/join/tok en",
		"/café":            "/café",
	} {
		if got := SafeNext(raw); got != want {
			t.Errorf("SafeNext(%q) = %q, want %q", raw, got, want)
		}
	}
}

// ─── URLSearchParams ────────────────────────────────────────────────────

func TestSearchParams(t *testing.T) {
	p := ParseQuery("a=1&next=%2Fjoin%2Fx+y&&b&a=2&bad=%zz&plus=%2B&utf=%C3%A9&broken=%FF")
	for name, want := range map[string]string{
		"a": "1", "next": "/join/x y", "b": "", "bad": "%zz", "plus": "+", "utf": "é", "broken": "�",
	} {
		if got, ok := p.Get(name); !ok || got != want {
			t.Errorf("Get(%q) = %q, %v; want %q", name, got, ok, want)
		}
	}
	if _, ok := p.Get("missing"); ok {
		t.Error("missing name found")
	}
	p.Set("a", "x")
	if got := p.String(); got != "a=x&next=%2Fjoin%2Fx+y&b=&bad=%25zz&plus=%2B&utf=%C3%A9&broken=%EF%BF%BD" {
		t.Errorf("String() = %q", got)
	}
	// The serialiser keeps *-._ and encodes ~, unlike url.QueryEscape.
	q := &SearchParams{}
	q.Append("k", "a*b~c d/é")
	if got := q.String(); got != "k=a*b%7Ec+d%2F%C3%A9" {
		t.Errorf("encode = %q", got)
	}
	if got, _ := NewSearchParams("?logout_token=t").Get("logout_token"); got != "t" {
		t.Errorf("leading ? not dropped: %q", got)
	}
	if _, ok := ParseQuery("?next=x").Get("next"); ok {
		t.Error("a URL's own query keeps a leading ? in the name")
	}
}

func TestAt(t *testing.T) {
	for _, c := range [][3]string{
		// The production bug: the internal port must not survive on the
		// public name.
		{"http://authentik-server:9000/application/o/authorize/", "https://auth.example.com", "https://auth.example.com/application/o/authorize/"},
		{"https://auth.example.com/application/o/token/", "http://authentik-server:9000", "http://authentik-server:9000/application/o/token/"},
		{"https://auth.example.com:8443/x?y=1#z", "https://auth.example.com", "https://auth.example.com/x?y=1#z"},
		{"https://auth.example.com", "http://127.0.0.1:9000/base", "http://127.0.0.1:9000/"},
	} {
		got, err := at(c[0], c[1])
		if err != nil || got != c[2] {
			t.Errorf("at(%q, %q) = %q, %v; want %q", c[0], c[1], got, err, c[2])
		}
	}
	if _, err := at("/relative", "https://x.example"); err == nil {
		t.Error("a relative endpoint must not resolve")
	}
}

// ─── Discovery ──────────────────────────────────────────────────────────

func TestDiscoveryEndpointsAndIssuers(t *testing.T) {
	idp := newFakeIdP(t)
	cfg := idp.config()
	// The browser's address differs from the server's.
	cfg.PublicOrigin = "https://auth.example.com"
	c := NewClient(cfg, 5*time.Second)

	e, err := c.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if e.Authorization != "https://auth.example.com"+issuerPath+"/authorize?prompt=login" {
		t.Errorf("authorization = %q", e.Authorization)
	}
	if e.Token != idp.URL+issuerPath+"/token" || e.UserInfo != idp.URL+issuerPath+"/userinfo" || e.JWKS != idp.URL+issuerPath+"/jwks" {
		t.Errorf("server-side endpoints = %+v", e)
	}
	if e.EndSession != "https://auth.example.com"+issuerPath+"/end-session/" {
		t.Errorf("end session = %q", e.EndSession)
	}
	want := []string{idp.URL + issuerPath, "https://auth.example.com" + issuerPath}
	if strings.Join(e.Issuers, " ") != strings.Join(want, " ") {
		t.Errorf("issuers = %v, want %v", e.Issuers, want)
	}

	end, err := c.EndSessionURL(context.Background())
	if err != nil || end != e.EndSession {
		t.Errorf("EndSessionURL = %q, %v", end, err)
	}
}

func TestDiscoveryCache(t *testing.T) {
	idp := newFakeIdP(t)
	c := idp.client()
	now := time.Unix(1_800_000_000, 0)
	c.SetClock(func() time.Time { return now })
	ctx := context.Background()

	first, err := c.Discover(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Discover(ctx); err != nil || idp.discoveryHits.Load() != 1 {
		t.Fatalf("within ten minutes the document is not asked again: hits=%d err=%v", idp.discoveryHits.Load(), err)
	}

	// Past the TTL it is asked again.
	now = now.Add(10*time.Minute + time.Second)
	if _, err := c.Discover(ctx); err != nil || idp.discoveryHits.Load() != 2 {
		t.Fatalf("after ten minutes: hits=%d err=%v", idp.discoveryHits.Load(), err)
	}

	// A provider that blinks does not take sign-in down: the last good
	// answer stands, and every call keeps trying.
	for _, failure := range []string{"500", "garbage"} {
		idp.failDiscovery.Store(failure)
		now = now.Add(11 * time.Minute)
		hits := idp.discoveryHits.Load()
		got, err := c.Discover(ctx)
		if err != nil || got.Token != first.Token {
			t.Fatalf("%s: stale answer not used: %+v %v", failure, got, err)
		}
		if _, _ = c.Discover(ctx); idp.discoveryHits.Load() != hits+2 {
			t.Fatalf("%s: a stale answer does not reset the clock", failure)
		}
	}

	// A document that parses but lacks endpoints is an error, cache or not.
	idp.failDiscovery.Store("incomplete")
	if _, err := c.Discover(ctx); err == nil || !strings.Contains(err.Error(), "authorization_endpoint") {
		t.Fatalf("incomplete document: %v", err)
	}

	// Nothing remembered and nothing answering: the error goes up.
	idp.failDiscovery.Store("500")
	fresh := idp.client()
	if _, err := fresh.Discover(ctx); err == nil {
		t.Fatal("no document and no cache must fail")
	}
}

func TestDiscoveryWithoutProvider(t *testing.T) {
	c := NewClient(nil, time.Second)
	if c.Configured() {
		t.Fatal("configured without a provider")
	}
	if u, err := c.EndSessionURL(context.Background()); u != "" || err != nil {
		t.Fatalf("EndSessionURL = %q, %v", u, err)
	}
	if _, err := c.Discover(context.Background()); err == nil {
		t.Fatal("discovery without a provider")
	}
}

func TestAuthorizeURL(t *testing.T) {
	idp := newFakeIdP(t)
	c := idp.client()
	got, err := c.AuthorizeURL(context.Background(), "the-state", "the-challenge")
	if err != nil {
		t.Fatal(err)
	}
	want := idp.URL + issuerPath + "/authorize?prompt=login&client_id=tabup-tests" +
		"&redirect_uri=https%3A%2F%2Ftabup.example%2Fapi%2Fauth%2Fcallback&response_type=code" +
		"&scope=openid+email+profile&state=the-state&code_challenge=the-challenge&code_challenge_method=S256"
	if got != want {
		t.Fatalf("AuthorizeURL\n got %s\nwant %s", got, want)
	}
}

// ─── Code for identity ──────────────────────────────────────────────────

func TestExchangeCode(t *testing.T) {
	idp := newFakeIdP(t)
	c := idp.client()
	ctx := context.Background()

	id, err := c.ExchangeCode(ctx, "good-code", "the-verifier")
	if err != nil {
		t.Fatal(err)
	}
	if id.Sub != "sub-1" || id.Email != "ana@example.com" || id.Name == nil || *id.Name != "Ana" || id.EmailVerified {
		t.Fatalf("identity = %+v", id)
	}
	form, _ := idp.lastTokenForm.Load().(string)
	for _, part := range []string{"grant_type=authorization_code", "code=good-code", "code_verifier=the-verifier",
		"client_id=tabup-tests", "client_secret=secret"} {
		if !strings.Contains(form, part) {
			t.Errorf("token request lacks %q: %s", part, form)
		}
	}

	// email_verified counts only as the boolean true.
	idp.userinfo = map[string]any{"sub": "s", "email": "a@b.co", "email_verified": "true"}
	if id, _ := c.ExchangeCode(ctx, "good-code", "v"); id.EmailVerified || id.Name != nil {
		t.Errorf("a string is not a verification: %+v", id)
	}
	idp.userinfo = map[string]any{"sub": "s", "email": "a@b.co", "email_verified": true}
	if id, _ := c.ExchangeCode(ctx, "good-code", "v"); !id.EmailVerified {
		t.Error("true not read")
	}

	idp.userinfo = map[string]any{"sub": "s"}
	if _, err := c.ExchangeCode(ctx, "good-code", "v"); err == nil {
		t.Error("no email must fail")
	}
	if _, err := c.ExchangeCode(ctx, "bad-code", "v"); err == nil || !strings.Contains(err.Error(), "invalid_grant") {
		t.Errorf("refused code: %v", err)
	}
}

// ─── Back-channel logout ────────────────────────────────────────────────

func sign(t *testing.T, key *rsa.PrivateKey, header, claims map[string]any) string {
	t.Helper()
	enc := func(v map[string]any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return base64.RawURLEncoding.EncodeToString(b)
	}
	signed := enc(header) + "." + enc(claims)
	digest := sha256.Sum256([]byte(signed))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return signed + "." + base64.RawURLEncoding.EncodeToString(sig)
}

type tokenOpts struct {
	header map[string]any // merged over the default header; absent deletes
	claims map[string]any // merged over the defaults; absent deletes
	key    *rsa.PrivateKey
}

// absent removes a key from the header or the claims (nil would be JSON null).
type absentKey struct{}

var absent = absentKey{}

func merge(dst, src map[string]any) {
	for k, v := range src {
		if v == absent {
			delete(dst, k)
		} else {
			dst[k] = v
		}
	}
}

var jtiCounter atomic.Int64

func (idp *fakeIdP) logoutToken(t *testing.T, now time.Time, o tokenOpts) string {
	t.Helper()
	key, _ := keys(t)
	if o.key != nil {
		key = o.key
	}
	header := map[string]any{"alg": "RS256", "kid": testKID, "typ": "logout+jwt"}
	merge(header, o.header)
	claims := map[string]any{
		"iss":    idp.URL + issuerPath,
		"aud":    testClientID,
		"iat":    now.Unix(),
		"exp":    now.Unix() + 3600,
		"jti":    "jti-" + big.NewInt(jtiCounter.Add(1)).String(),
		"events": map[string]any{logoutEvent: map[string]any{}},
		"sub":    "sub-1",
		"sid":    "sid-1",
	}
	merge(claims, o.claims)
	return sign(t, key, header, claims)
}

func TestVerifyLogout(t *testing.T) {
	idp := newFakeIdP(t)
	c := idp.client()
	now := time.Now()
	c.SetClock(func() time.Time { return now })
	ctx := context.Background()
	_, impostor := keys(t)

	good, err := c.VerifyLogout(ctx, idp.logoutToken(t, now, tokenOpts{}))
	if err != nil || good == nil || good.Sub != "sub-1" || good.Sid != "sid-1" {
		t.Fatalf("good token: %+v, %v", good, err)
	}

	for name, o := range map[string]tokenOpts{
		"signed with another key":  {key: impostor},
		"alg none":                 {header: map[string]any{"alg": "none"}},
		"alg HS256":                {header: map[string]any{"alg": "HS256"}},
		"typ of something else":    {header: map[string]any{"typ": "at+jwt"}},
		"typ null":                 {header: map[string]any{"typ": nil}},
		"a kid nobody published":   {header: map[string]any{"kid": "rotated-away"}},
		"another issuer":           {claims: map[string]any{"iss": idp.URL + "/other"}},
		"another audience":         {claims: map[string]any{"aud": "other-app"}},
		"audience list without us": {claims: map[string]any{"aud": []any{"a", "b"}}},
		"expired":                  {claims: map[string]any{"exp": now.Unix() - 7200}},
		"issued in the future":     {claims: map[string]any{"iat": now.Unix() + 3600}},
		"no iat":                   {claims: map[string]any{"iat": absent}},
		"iat as a string":          {claims: map[string]any{"iat": "1700000000"}},
		"no jti":                   {claims: map[string]any{"jti": absent}},
		"blank jti":                {claims: map[string]any{"jti": "  "}},
		"no logout event":          {claims: map[string]any{"events": map[string]any{}}},
		"events as a list":         {claims: map[string]any{"events": []any{logoutEvent}}},
		"a nonce (id_token)":       {claims: map[string]any{"nonce": "n"}},
		"a null nonce":             {claims: map[string]any{"nonce": nil}},
		"events null":              {claims: map[string]any{"events": nil}},
		"neither sub nor sid":      {claims: map[string]any{"sub": absent, "sid": absent}},
		"empty sub and no sid":     {claims: map[string]any{"sub": "", "sid": absent}},
	} {
		got, err := c.VerifyLogout(ctx, idp.logoutToken(t, now, o))
		if err != nil || got != nil {
			t.Errorf("%s: believed (%+v, %v)", name, got, err)
		}
	}

	// typ:null was refused above because the header carried it; a missing
	// typ, an audience list with us, a trailing slash on the issuer, and no
	// kid at all (every key tried) are all fine.
	for name, o := range map[string]tokenOpts{
		"no typ":                {header: map[string]any{"typ": absent}},
		"typ JWT":               {header: map[string]any{"typ": "JWT"}},
		"audience list with us": {claims: map[string]any{"aud": []any{"x", testClientID}}},
		"issuer with slash":     {claims: map[string]any{"iss": idp.URL + issuerPath + "/"}},
		"no kid":                {header: map[string]any{"kid": absent}},
		"sid only":              {claims: map[string]any{"sub": absent}},
		"exp within the margin": {claims: map[string]any{"exp": now.Unix() - 60}},
		"no exp":                {claims: map[string]any{"exp": absent}},
	} {
		if got, err := c.VerifyLogout(ctx, idp.logoutToken(t, now, o)); err != nil || got == nil {
			t.Errorf("%s: refused (%v)", name, err)
		}
	}

	for _, raw := range []string{"", "not-a-jwt", "a.b", "a.b.c.d", "!!!.###.$$$"} {
		if got, err := c.VerifyLogout(ctx, raw); got != nil || err != nil {
			t.Errorf("%q: %+v, %v", raw, got, err)
		}
	}
}

func TestVerifyLogoutReplay(t *testing.T) {
	idp := newFakeIdP(t)
	c := idp.client()
	now := time.Now()
	c.SetClock(func() time.Time { return now })
	ctx := context.Background()

	token := idp.logoutToken(t, now, tokenOpts{claims: map[string]any{"jti": "same-jti", "exp": absent}})
	if got, _ := c.VerifyLogout(ctx, token); got == nil {
		t.Fatal("first time refused")
	}
	if got, err := c.VerifyLogout(ctx, token); got != nil || err != nil {
		t.Fatalf("replay believed: %+v %v", got, err)
	}
	// The jti is compared trimmed.
	padded := idp.logoutToken(t, now, tokenOpts{claims: map[string]any{"jti": " same-jti "}})
	if got, _ := c.VerifyLogout(ctx, padded); got != nil {
		t.Fatal("the same jti with spaces is a replay")
	}

	// An invalid token does not poison the cache: its jti stays usable.
	_, impostor := keys(t)
	forged := idp.logoutToken(t, now, tokenOpts{key: impostor, claims: map[string]any{"jti": "later"}})
	if got, _ := c.VerifyLogout(ctx, forged); got != nil {
		t.Fatal("forged token believed")
	}
	if got, _ := c.VerifyLogout(ctx, idp.logoutToken(t, now, tokenOpts{claims: map[string]any{"jti": "later"}})); got == nil {
		t.Fatal("a forged token blocked the real one")
	}

	// Ten minutes later the jti is forgotten (and the token, without exp,
	// is still acceptable).
	now = now.Add(10*time.Minute + time.Second)
	if got, _ := c.VerifyLogout(ctx, token); got == nil {
		t.Fatal("jti not forgotten after ten minutes")
	}
}

func TestVerifyLogoutUnavailable(t *testing.T) {
	ctx := context.Background()
	now := time.Now()

	// The provider does not answer: ours, 503.
	idp := newFakeIdP(t)
	token := idp.logoutToken(t, now, tokenOpts{})
	idp.failDiscovery.Store("500")
	if got, err := idp.client().VerifyLogout(ctx, token); err == nil || got != nil {
		t.Fatalf("no discovery: %+v %v", got, err)
	}

	// No jwks_uri advertised.
	idp2 := newFakeIdP(t)
	idp2.doc = map[string]any{"jwks_uri": absent}
	if got, err := idp2.client().VerifyLogout(ctx, idp2.logoutToken(t, now, tokenOpts{})); err == nil || got != nil {
		t.Fatalf("no jwks_uri: %+v %v", got, err)
	}

	// A header that is JSON null threw in Node: 503, not 400.
	null := base64.RawURLEncoding.EncodeToString([]byte("null"))
	if _, err := newFakeIdP(t).client().VerifyLogout(ctx, null+"."+null+".AAAA"); err == nil {
		t.Fatal("null header must be an error")
	}
}

func TestJWKSCache(t *testing.T) {
	idp := newFakeIdP(t)
	c := idp.client()
	now := time.Now()
	c.SetClock(func() time.Time { return now })
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if got, _ := c.VerifyLogout(ctx, idp.logoutToken(t, now, tokenOpts{})); got == nil {
			t.Fatal("refused")
		}
	}
	if idp.jwksHits.Load() != 1 {
		t.Fatalf("jwks fetched %d times", idp.jwksHits.Load())
	}
	now = now.Add(11 * time.Minute)
	if got, _ := c.VerifyLogout(ctx, idp.logoutToken(t, now, tokenOpts{})); got == nil || idp.jwksHits.Load() != 2 {
		t.Fatalf("jwks not refreshed: %d", idp.jwksHits.Load())
	}
}

func TestDecodeBase64URLIsLenient(t *testing.T) {
	want := []byte{0xfb, 0xff, 0xbf}
	for _, s := range []string{"-_-_", "+/+/", "-_-_==", "-_ -_\n", "-_-_=junk"} {
		if got := decodeBase64URL(s); string(got) != string(want) {
			t.Errorf("decode(%q) = %x", s, got)
		}
	}
}
