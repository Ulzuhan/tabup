package httpapi

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ulzuhan/tabup/internal/auth"
	"github.com/Ulzuhan/tabup/internal/config"
	"github.com/Ulzuhan/tabup/internal/db"
	"github.com/Ulzuhan/tabup/internal/oidc"
)

// ─── A provider that signs for real, and a server pointed at it ─────────

var (
	idpKeyOnce sync.Once
	idpKey     *rsa.PrivateKey
)

func signingKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	idpKeyOnce.Do(func() {
		var err error
		if idpKey, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
			panic(err)
		}
	})
	return idpKey
}

type testIdP struct {
	*httptest.Server
	sub          string
	down         atomic.Bool
	discoveryHit atomic.Int64
}

func (p *testIdP) issuer() string { return p.URL + "/application/o/tabup" }

func newTestIdP(t *testing.T) *testIdP {
	t.Helper()
	key := signingKey(t)
	p := &testIdP{sub: "sub-ana"}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		iss := p.issuer()
		switch {
		case strings.HasSuffix(r.URL.Path, "/.well-known/openid-configuration"):
			p.discoveryHit.Add(1)
			if p.down.Load() {
				w.WriteHeader(502)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{
				"issuer": iss, "authorization_endpoint": iss + "/authorize",
				"token_endpoint": iss + "/token", "userinfo_endpoint": iss + "/userinfo",
				"end_session_endpoint": iss + "/logout", "jwks_uri": iss + "/certs",
			})
		case strings.HasSuffix(r.URL.Path, "/certs"):
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]any{
				"kty": "RSA", "kid": "k1", "alg": "RS256", "use": "sig",
				"n": base64.RawURLEncoding.EncodeToString(key.PublicKey.N.Bytes()),
				"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.PublicKey.E)).Bytes()),
			}}})
		case strings.HasSuffix(r.URL.Path, "/token"):
			_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "at", "token_type": "Bearer"})
		case strings.HasSuffix(r.URL.Path, "/userinfo"):
			_ = json.NewEncoder(w).Encode(map[string]any{"sub": p.sub, "email": p.sub + "@Example.com", "name": "Ana"})
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(p.Close)
	return p
}

// logoutToken signs a logout token; claims override the defaults, and a
// value of nil removes the claim.
func (p *testIdP) logoutToken(t *testing.T, claims map[string]any) string {
	t.Helper()
	now := time.Now().Unix()
	c := map[string]any{
		"iss": p.issuer(), "aud": "tabup-tests", "iat": now, "exp": now + 3600,
		"jti":    oidc.NewVerifier(),
		"events": map[string]any{"http://schemas.openid.net/event/backchannel-logout": map[string]any{}},
		"sub":    p.sub, "sid": "sid",
	}
	for k, v := range claims {
		if v == nil {
			delete(c, k)
		} else {
			c[k] = v
		}
	}
	enc := func(v any) string { b, _ := json.Marshal(v); return base64.RawURLEncoding.EncodeToString(b) }
	signed := enc(map[string]string{"alg": "RS256", "kid": "k1", "typ": "logout+jwt"}) + "." + enc(c)
	digest := sha256.Sum256([]byte(signed))
	sig, err := rsa.SignPKCS1v15(rand.Reader, signingKey(t), crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return signed + "." + base64.RawURLEncoding.EncodeToString(sig)
}

type identityEnv struct {
	ts   *httptest.Server
	auth *auth.Service
	db   *sql.DB
	idp  *testIdP
}

// newIdentityServer starts the server, with a provider when withIdP.
func newIdentityServer(t *testing.T, withIdP bool) *identityEnv {
	t.Helper()
	sqlDB, err := db.Open(filepath.Join(t.TempDir(), "tabup.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	if err := db.Migrate(context.Background(), sqlDB, nil); err != nil {
		t.Fatal(err)
	}
	env := &identityEnv{db: sqlDB}
	cfg := config.Config{Registration: config.RegistrationApproval, OIDCTimeout: 5 * time.Second}
	if withIdP {
		env.idp = newTestIdP(t)
		cfg.OIDC = &config.OIDC{
			Issuer: env.idp.issuer(), PublicOrigin: env.idp.URL, InternalOrigin: env.idp.URL,
			ClientID: "tabup-tests", ClientSecret: "secret", RedirectURI: "https://tabup.example/api/auth/callback",
		}
	}
	env.auth = auth.New(sqlDB, auth.Options{Registration: cfg.Registration, OIDCConfigured: cfg.OIDCConfigured()})
	s, err := New(Options{
		Config: cfg, DB: sqlDB, Auth: env.auth,
		Deps:   Deps{SessionEnder: NewSessionEnder(cfg)},
		Logger: log.New(io.Discard, "", 0),
	})
	if err != nil {
		t.Fatal(err)
	}
	env.ts = httptest.NewServer(s)
	t.Cleanup(env.ts.Close)
	return env
}

// signIn creates an account (the first is the admin) and returns its
// session cookie, "tabup_session=<token>".
func (e *identityEnv) signIn(t *testing.T, email string, approved bool) (*auth.User, string) {
	t.Helper()
	ctx := context.Background()
	u, err := e.auth.CreateUser(ctx, email, strings.Split(email, "@")[0], "a long password", approved)
	if err != nil || u == nil {
		t.Fatalf("CreateUser: %v", err)
	}
	rec := httptest.NewRecorder()
	if err := e.auth.CreateSession(ctx, rec, u.ID); err != nil {
		t.Fatal(err)
	}
	return u, strings.Split(rec.Header().Get("Set-Cookie"), ";")[0]
}

func cookieNamed(h http.Header, name string) string {
	for _, line := range h.Values("Set-Cookie") {
		if strings.HasPrefix(line, name+"=") {
			return line
		}
	}
	return ""
}

// ─── /api/auth/oidc and /api/auth/callback ──────────────────────────────

func TestOIDCStart(t *testing.T) {
	off := newIdentityServer(t, false)
	got := do(t, off.ts, "GET", "/api/auth/oidc", "", nil)
	if got.status != 503 || got.body != `{"error":"Sign-in is not configured on this instance"}` {
		t.Fatalf("without a provider: %d %s", got.status, got.body)
	}

	env := newIdentityServer(t, true)
	got = do(t, env.ts, "GET", "/api/auth/oidc?next=%2Fjoin%2Fabc%3Fx%3D1", "", nil)
	if got.status != 307 || got.body != "" {
		t.Fatalf("start: %d %q", got.status, got.body)
	}
	loc, err := url.Parse(got.header.Get("Location"))
	if err != nil || loc.Scheme+"://"+loc.Host+loc.Path != env.idp.issuer()+"/authorize" {
		t.Fatalf("Location = %q", got.header.Get("Location"))
	}
	q := loc.Query()
	if q.Get("client_id") != "tabup-tests" || q.Get("response_type") != "code" ||
		q.Get("scope") != "openid email profile" || q.Get("code_challenge_method") != "S256" {
		t.Fatalf("authorize query = %v", q)
	}

	line := cookieNamed(got.header, "tabup_oidc")
	attrs := strings.SplitN(line, "; ", 2)
	if len(attrs) != 2 || !strings.HasPrefix(attrs[1], "Path=/; Expires=") ||
		!strings.HasSuffix(attrs[1], "; Max-Age=600; HttpOnly; SameSite=lax") {
		t.Fatalf("cookie = %q", line)
	}
	raw, err := url.PathUnescape(strings.TrimPrefix(attrs[0], "tabup_oidc="))
	if err != nil {
		t.Fatal(err)
	}
	var stored struct{ Verifier, State, Next string }
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		t.Fatalf("cookie value %q: %v", raw, err)
	}
	if !strings.HasPrefix(raw, `{"verifier":"`) || stored.Next != "/join/abc?x=1" {
		t.Fatalf("stored = %s", raw)
	}
	if q.Get("state") != stored.State || q.Get("code_challenge") != oidc.ChallengeFor(stored.Verifier) {
		t.Fatal("state or challenge do not match the cookie")
	}

	// An open redirect is refused before it is stored.
	got = do(t, env.ts, "GET", "/api/auth/oidc?next=%2F%5Cevil.com", "", nil)
	raw, _ = url.PathUnescape(strings.SplitN(strings.TrimPrefix(cookieNamed(got.header, "tabup_oidc"), "tabup_oidc="), ";", 2)[0])
	if !strings.HasSuffix(raw, `"next":"/"}`) {
		t.Fatalf("unsafe next stored: %s", raw)
	}

	// Somebody already signed in goes straight to where they asked.
	_, session := env.signIn(t, "ana@example.com", true)
	got = do(t, env.ts, "GET", "/api/auth/oidc?next=/settings", "", map[string]string{"Cookie": session})
	if got.status != 302 || got.header.Get("Location") != "/settings" || got.header.Get("Set-Cookie") != "" {
		t.Fatalf("signed in: %d %v", got.status, got.header)
	}
	// A next that is not a ByteString made Node's Headers throw.
	got = do(t, env.ts, "GET", "/api/auth/oidc?next=/%E6%97%A5", "", map[string]string{"Cookie": session})
	if got.status != 500 || got.body != "" {
		t.Fatalf("non-latin1 next: %d %q", got.status, got.body)
	}
	got = do(t, env.ts, "GET", "/api/auth/oidc?next=/caf%C3%A9", "", map[string]string{"Cookie": session})
	if got.status != 302 || got.header.Get("Location") != "/caf\xe9" {
		t.Fatalf("latin1 next: %d %q", got.status, got.header.Get("Location"))
	}
}

// start begins a sign-in and returns the state and the cookie to send back.
func (e *identityEnv) start(t *testing.T, next string) (state, cookie string) {
	t.Helper()
	got := do(t, e.ts, "GET", "/api/auth/oidc?next="+url.QueryEscape(next), "", nil)
	loc, _ := url.Parse(got.header.Get("Location"))
	return loc.Query().Get("state"), strings.Split(cookieNamed(got.header, "tabup_oidc"), ";")[0]
}

func TestOIDCCallback(t *testing.T) {
	env := newIdentityServer(t, true)

	state, cookie := env.start(t, "/join/abc")
	got := do(t, env.ts, "GET", "/api/auth/callback?code=c&state="+url.QueryEscape(state), "",
		map[string]string{"Cookie": cookie})
	if got.status != 302 || got.header.Get("Location") != "/join/abc" {
		t.Fatalf("callback: %d %v", got.status, got.header)
	}
	cookies := got.header.Values("Set-Cookie")
	if len(cookies) != 2 || cookies[0] != clearOIDCCookie || !strings.HasPrefix(cookies[1], "tabup_session=") {
		t.Fatalf("cookies = %q", cookies)
	}
	me := do(t, env.ts, "GET", "/api/auth/me", "", map[string]string{"Cookie": strings.Split(cookies[1], ";")[0]})
	if !strings.Contains(me.body, `"email":"sub-ana@example.com"`) || !strings.Contains(me.body, `"admin":false`) {
		t.Fatalf("me = %s", me.body)
	}

	refusals := map[string][2]string{
		"wrong state":   {"/api/auth/callback?code=c&state=other", cookie},
		"no code":       {"/api/auth/callback?state=" + url.QueryEscape(state), cookie},
		"no cookie":     {"/api/auth/callback?code=c&state=" + url.QueryEscape(state), ""},
		"broken cookie": {"/api/auth/callback?code=c&state=x", "tabup_oidc=%7Bnope"},
		"no verifier":   {"/api/auth/callback?code=c&state=x", "tabup_oidc=" + encodeURIComponent(`{"state":"x"}`)},
		"numeric state": {"/api/auth/callback?code=c&state=5", "tabup_oidc=" + encodeURIComponent(`{"state":5,"verifier":"v"}`)},
		"cookie a list": {"/api/auth/callback?code=c&state=x", "tabup_oidc=" + encodeURIComponent(`["x"]`)},
	}
	for name, c := range refusals {
		h := map[string]string{}
		if c[1] != "" {
			h["Cookie"] = c[1]
		}
		got := do(t, env.ts, "GET", c[0], "", h)
		if got.status != 302 || got.header.Get("Location") != "/?error=signin" ||
			strings.Join(got.header.Values("Set-Cookie"), "|") != clearOIDCCookie {
			t.Errorf("%s: %d %v", name, got.status, got.header)
		}
	}

	// `null` parsed, and `null.state` threw in Node.
	got = do(t, env.ts, "GET", "/api/auth/callback?code=c&state=x", "", map[string]string{"Cookie": "tabup_oidc=null"})
	if got.status != 500 {
		t.Errorf("null cookie: %d", got.status)
	}

	// The provider refusing is a quiet failure too.
	fresh := newIdentityServer(t, true)
	fresh.idp.down.Store(true)
	got = do(t, fresh.ts, "GET", "/api/auth/callback?code=c&state=x", "",
		map[string]string{"Cookie": "tabup_oidc=" + encodeURIComponent(`{"state":"x","verifier":"v","next":"/a"}`)})
	if got.status != 302 || got.header.Get("Location") != "/?error=signin" {
		t.Errorf("provider down: %d %v", got.status, got.header)
	}

	off := newIdentityServer(t, false)
	got = do(t, off.ts, "GET", "/api/auth/callback?code=c&state=x", "", nil)
	if got.status != 302 || got.header.Get("Location") != "/" || got.header.Get("Set-Cookie") != "" {
		t.Errorf("without a provider: %d %v", got.status, got.header)
	}
}

func TestLogoutUsesTheProvidersEndSession(t *testing.T) {
	env := newIdentityServer(t, true)
	got := do(t, env.ts, "POST", "/api/auth/logout", "", nil)
	want := `{"ok":true,"next":"` + env.idp.issuer() + `/logout"}`
	if got.status != 200 || got.body != want {
		t.Fatalf("logout: %d %s, want %s", got.status, got.body, want)
	}
	// Shared cache: the sign-in that follows does not ask again.
	hits := env.idp.discoveryHit.Load()
	env.start(t, "/")
	if env.idp.discoveryHit.Load() != hits {
		t.Fatal("the sign-in routes and the logout route do not share the discovery cache")
	}
}

// ─── /api/auth/backchannel-logout ───────────────────────────────────────

func postForm(t *testing.T, ts *httptest.Server, body string, headers map[string]string) call {
	t.Helper()
	h := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
	for k, v := range headers {
		h[k] = v
	}
	return do(t, ts, "POST", "/api/auth/backchannel-logout", body, h)
}

func TestBackchannelLogout(t *testing.T) {
	off := newIdentityServer(t, false)
	if got := postForm(t, off.ts, "logout_token=x", nil); got.status != 404 || got.body != `{"error":"not_configured"}` {
		t.Fatalf("without a provider: %d %s", got.status, got.body)
	}

	env := newIdentityServer(t, true)
	// A live session of the person the provider is about to sign out.
	state, cookie := env.start(t, "/")
	signedIn := do(t, env.ts, "GET", "/api/auth/callback?code=c&state="+url.QueryEscape(state), "",
		map[string]string{"Cookie": cookie})
	session := strings.Split(cookieNamed(signedIn.header, "tabup_session"), ";")[0]
	who := func() string {
		return do(t, env.ts, "GET", "/api/auth/me", "", map[string]string{"Cookie": session}).body
	}
	if !strings.Contains(who(), "sub-ana@example.com") {
		t.Fatal("no session to end")
	}

	for name, c := range map[string]struct {
		body    string
		headers map[string]string
		status  int
		answer  string
	}{
		"not a form":       {"logout_token=x", map[string]string{"Content-Type": "application/json"}, 400, `{"error":"unsupported_media_type"}`},
		"no token":         {"", nil, 400, `{"error":"missing logout_token"}`},
		"empty token":      {"logout_token=&x=1", nil, 400, `{"error":"missing logout_token"}`},
		"not a JWT":        {"logout_token=esto-no-es-un-jwt", nil, 400, `{"error":"invalid logout_token"}`},
		"another audience": {"logout_token=" + env.idp.logoutToken(t, map[string]any{"aud": "other"}), nil, 400, `{"error":"invalid logout_token"}`},
		"declared 64 KiB":  {"logout_token=" + strings.Repeat("A", 64*1024), nil, 413, `{"error":"payload_too_large"}`},
	} {
		got := postForm(t, env.ts, c.body, c.headers)
		if got.status != c.status || got.body != c.answer {
			t.Errorf("%s: %d %s", name, got.status, got.body)
		}
	}

	// A body that does not declare its length is counted as it arrives.
	pr, pw := io.Pipe()
	go func() {
		_, _ = pw.Write([]byte("logout_token=" + strings.Repeat("A", 20*1024)))
		pw.Close()
	}()
	req, _ := http.NewRequest("POST", env.ts.URL+"/api/auth/backchannel-logout", pr)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 413 {
		t.Errorf("chunked 20 KiB: %d", res.StatusCode)
	}

	// Somebody this instance does not know: valid, nothing to do.
	if got := postForm(t, env.ts, "logout_token="+env.idp.logoutToken(t, map[string]any{"sub": "nobody"}), nil); got.status != 200 || got.body != `{"ok":true}` {
		t.Fatalf("unknown sub: %d %s", got.status, got.body)
	}
	if !strings.Contains(who(), "sub-ana@example.com") {
		t.Fatal("somebody else's notice ended this session")
	}

	token := env.idp.logoutToken(t, nil)
	got := postForm(t, env.ts, "logout_token="+token, nil)
	if got.status != 200 || got.body != `{"ok":true}` || got.header.Get("Set-Cookie") != "" {
		t.Fatalf("the real notice: %d %s %v", got.status, got.body, got.header)
	}
	if !strings.Contains(who(), `"user":null`) {
		t.Fatalf("the session survived: %s", who())
	}
	if got := postForm(t, env.ts, "logout_token="+token, nil); got.status != 400 {
		t.Fatalf("replayed notice: %d", got.status)
	}

	// The provider cannot be asked (fresh server, nothing cached): 503.
	down := newIdentityServer(t, true)
	down.idp.down.Store(true)
	if got := postForm(t, down.ts, "logout_token="+down.idp.logoutToken(t, nil), nil); got.status != 503 ||
		got.body != `{"error":"verification unavailable"}` {
		t.Fatalf("provider down: %d %s", got.status, got.body)
	}
}

// ─── Admin and reset links ──────────────────────────────────────────────

func TestAdminIsNobodyWithAProvider(t *testing.T) {
	env := newIdentityServer(t, true)
	admin, session := env.signIn(t, "first@example.com", true)
	if admin.Role != "admin" {
		t.Fatal("the first account should hold the role")
	}
	h := map[string]string{"Cookie": session}
	for _, c := range [][3]string{
		{"GET", "/api/admin/users", ""},
		{"POST", "/api/admin/users", `{"id":"x","action":"approve"}`},
		{"GET", "/api/admin/errors", ""},
		{"POST", "/api/admin/errors", `{}`},
	} {
		got := do(t, env.ts, c[0], c[1], c[2], h)
		if got.status != 403 || !strings.Contains(got.body, `"code":"not_allowed"`) {
			t.Errorf("%s %s: %d %s", c[0], c[1], got.status, got.body)
		}
	}
	for _, method := range []string{"GET", "POST"} {
		if got := do(t, env.ts, method, "/api/auth/reset?token=x", `{}`, nil); got.status != 404 {
			t.Errorf("%s reset with a provider: %d", method, got.status)
		}
	}
}

func TestAdminUsers(t *testing.T) {
	env := newIdentityServer(t, false)
	admin, session := env.signIn(t, "admin@example.com", true)
	waiting, _ := env.signIn(t, "ana@example.com", false)
	_, ordinary := env.signIn(t, "bea@example.com", true)
	h := map[string]string{"Cookie": session}

	if got := do(t, env.ts, "GET", "/api/admin/users", "", map[string]string{"Cookie": ordinary}); got.status != 403 {
		t.Fatalf("ordinary account: %d", got.status)
	}
	if got := do(t, env.ts, "GET", "/api/admin/users", "", nil); got.status != 403 {
		t.Fatalf("stranger: %d", got.status)
	}

	got := do(t, env.ts, "GET", "/api/admin/users", "", h)
	want := `{"pending":[{"id":"` + waiting.ID + `","email":"ana@example.com","name":"ana","createdAt":` +
		jsNumberString(float64(waiting.CreatedAt)) + `}],"users":[{"id":"` + admin.ID +
		`","email":"admin@example.com","name":"admin","role":"admin","createdAt":` + jsNumberString(float64(admin.CreatedAt)) + `},`
	if got.status != 200 || !strings.HasPrefix(got.body, want) {
		t.Fatalf("snapshot:\n got %s\nwant %s…", got.body, want)
	}

	for body, answer := range map[string]string{
		`{}`:       `{"error":"A required field is missing","code":"missing_field","field":"id"}`,
		`{"id":0}`: `"code":"missing_field"`,
		`{"id":"` + strings.Repeat("0", 32) + `","action":"reset-link"}`: `"code":"not_found"`,
		`{"id":5,"action":"approve"}`:                                    `"code":"not_found"`,
		`{"id":"x","action":"password","password":"short"}`:              `"code":"password_short"`,
	} {
		got := do(t, env.ts, "POST", "/api/admin/users", body, h)
		if !strings.Contains(got.body, answer) {
			t.Errorf("%s: %d %s", body, got.status, got.body)
		}
	}
	// An id better-sqlite3 could not bind threw inside the try.
	if got := do(t, env.ts, "POST", "/api/admin/users", `{"id":true}`, h); got.status != 500 || !strings.Contains(got.body, `"save_failed"`) {
		t.Errorf("boolean id: %d %s", got.status, got.body)
	}

	got = do(t, env.ts, "POST", "/api/admin/users", `{"id":"`+waiting.ID+`","action":"reset-link"}`, h)
	var link struct {
		Token     string `json:"token"`
		ExpiresAt int64  `json:"expiresAt"`
		Email     string `json:"email"`
	}
	if got.status != 200 || !strings.HasPrefix(got.body, `{"token":"`) || json.Unmarshal([]byte(got.body), &link) != nil ||
		link.Email != "ana@example.com" || !strings.Contains(got.body, `","expiresAt":`) {
		t.Fatalf("reset link: %d %s", got.status, got.body)
	}

	look := do(t, env.ts, "GET", "/api/auth/reset?token="+url.QueryEscape(link.Token), "", nil)
	if look.body != `{"state":"ok","email":"ana@example.com","name":"ana"}` {
		t.Fatalf("reading the link: %s", look.body)
	}
	if got := do(t, env.ts, "GET", "/api/auth/reset", "", nil); got.body != `{"state":"unknown"}` {
		t.Fatalf("no token: %s", got.body)
	}

	// A number is a password too: String(12345678).
	got = do(t, env.ts, "POST", "/api/auth/reset", `{"token":"`+link.Token+`","password":12345678}`, nil)
	if got.status != 200 || got.body != `{"ok":true,"pending":true}` || got.header.Get("Set-Cookie") != "" {
		t.Fatalf("redeeming for a waiting account: %d %s", got.status, got.body)
	}
	if u, _ := env.auth.Authenticate(context.Background(), "ana@example.com", "12345678"); u == nil {
		t.Fatal("the password was not set")
	}
	got = do(t, env.ts, "POST", "/api/auth/reset", `{"token":"`+link.Token+`","password":"another one"}`, nil)
	if got.status != 400 || got.body != `{"error":"used","code":"used"}` {
		t.Fatalf("spent link: %d %s", got.status, got.body)
	}

	if got := do(t, env.ts, "POST", "/api/admin/users", `{"id":"`+waiting.ID+`"}`, h); got.status != 200 ||
		!strings.HasPrefix(got.body, `{"pending":[],"users":[`) {
		t.Fatalf("approve: %d %s", got.status, got.body)
	}
}

func TestAdminErrors(t *testing.T) {
	env := newIdentityServer(t, false)
	_, session := env.signIn(t, "admin@example.com", true)
	h := map[string]string{"Cookie": session}

	if got := do(t, env.ts, "GET", "/api/admin/errors", "", h); got.status != 200 || got.body != `{"errors":[]}` {
		t.Fatalf("empty log: %d %s", got.status, got.body)
	}
	if _, err := env.db.Exec(`INSERT INTO error_log (id, context, message, stack, first_seen, last_seen, count, acknowledged_at)
		VALUES ('e1', 'ctx', 'boom', NULL, 1, 2, 3, NULL)`); err != nil {
		t.Fatal(err)
	}
	got := do(t, env.ts, "GET", "/api/admin/errors", "", h)
	if got.body != `{"errors":[{"id":"e1","context":"ctx","message":"boom","stack":null,"firstSeen":1,"lastSeen":2,"count":3,"acknowledgedAt":null}]}` {
		t.Fatalf("list: %s", got.body)
	}
	if got := do(t, env.ts, "POST", "/api/admin/errors", `{"id":"e1"}`, h); strings.Contains(got.body, `"acknowledgedAt":null`) {
		t.Fatalf("acknowledge: %s", got.body)
	}
	if got := do(t, env.ts, "POST", "/api/admin/errors", `{"id":true}`, h); got.status != 500 || got.body != "" {
		t.Fatalf("unbindable id: %d %q", got.status, got.body)
	}
	if got := do(t, env.ts, "POST", "/api/admin/errors", `nope`, h); got.status != 400 {
		t.Fatalf("bad JSON: %d", got.status)
	}
	if got := do(t, env.ts, "POST", "/api/admin/errors", `{"action":"clear"}`, h); got.body != `{"errors":[]}` {
		t.Fatalf("clear: %s", got.body)
	}
}

// ─── JavaScript semantics ───────────────────────────────────────────────

func TestJSValues(t *testing.T) {
	for f, want := range map[float64]string{
		0: "0", 1: "1", -2.5: "-2.5", 12345678: "12345678", 1e21: "1e+21", 1e20: "100000000000000000000",
		0.000001: "0.000001", 1e-7: "1e-7", 1.5e-7: "1.5e-7", 123456789012345680000: "123456789012345680000",
		0.30000000000000004: "0.30000000000000004",
	} {
		if got := jsNumberString(f); got != want {
			t.Errorf("String(%v) = %q, want %q", f, got, want)
		}
	}
	for _, c := range []struct {
		v    any
		want string
	}{
		{nil, ""}, {"x", "x"}, {true, "true"}, {map[string]any{}, "[object Object]"},
		{[]any{1.0, nil, "a", []any{2.0, 3.0}}, "1,,a,2,3"},
	} {
		if got := jsStringOrEmpty(c.v); got != c.want {
			t.Errorf("String(%v) = %q", c.v, got)
		}
	}
	if got := jsonStringify("a\"b\\c\n\x01 é"); got != `"a\"b\\c\n\u0001`+" é\"" {
		t.Errorf("stringify = %s", got)
	}
	if got := encodeURIComponent(`{"a":"/x y~*'()!é"}`); got != "%7B%22a%22%3A%22%2Fx%20y~*'()!%C3%A9%22%7D" {
		t.Errorf("encodeURIComponent = %s", got)
	}
	for v, want := range map[any]bool{nil: false, "": false, 0.0: false, "0": true, false: false, true: true, 2.0: true} {
		if jsTruthy(v) != want {
			t.Errorf("truthy(%v)", v)
		}
	}
}
