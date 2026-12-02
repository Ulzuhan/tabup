package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ulzuhan/tabup/internal/apierr"
	"github.com/Ulzuhan/tabup/internal/auth"
	"github.com/Ulzuhan/tabup/internal/config"
	"github.com/Ulzuhan/tabup/internal/db"
)

type fakeInvites struct{ redeemed []string }

func (f *fakeInvites) Read(_ context.Context, token string) (*InviteDetails, error) {
	if token != "good" {
		return nil, nil
	}
	return &InviteDetails{TripID: "0123456789abcdef0123456789abcdef", TripName: "Rome"}, nil
}

func (f *fakeInvites) Redeem(_ context.Context, token string, u *auth.User) (*RedeemedInvite, error) {
	if token != "good" {
		return nil, nil
	}
	f.redeemed = append(f.redeemed, u.Email)
	return &RedeemedInvite{TripID: "0123456789abcdef0123456789abcdef"}, nil
}

func newTestServer(t *testing.T, mode config.RegistrationMode, deps Deps) *httptest.Server {
	t.Helper()
	sqlDB, err := db.Open(filepath.Join(t.TempDir(), "tabup.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	if err := db.Migrate(context.Background(), sqlDB, nil); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Registration: mode}
	s, err := New(Options{
		Config: cfg,
		DB:     sqlDB,
		Auth:   auth.New(sqlDB, auth.Options{Registration: mode}),
		Deps:   deps,
		Logger: log.New(io.Discard, "", 0),
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	return ts
}

type call struct {
	status int
	body   string
	header http.Header
}

func do(t *testing.T, ts *httptest.Server, method, path, body string, headers map[string]string) call {
	t.Helper()
	req, err := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return call{res.StatusCode, string(b), res.Header}
}

func TestRoutingLikeNext(t *testing.T) {
	ts := newTestServer(t, config.RegistrationOpen, Deps{})

	c := do(t, ts, "PUT", "/api/auth/me", "", nil)
	if c.status != 405 || c.body != "" {
		t.Errorf("unknown method: %d %q", c.status, c.body)
	}
	c = do(t, ts, "OPTIONS", "/api/auth/me", "", nil)
	if c.status != 204 || c.header.Get("Allow") != "DELETE, GET, HEAD, OPTIONS, PATCH" {
		t.Errorf("OPTIONS: %d %q", c.status, c.header.Get("Allow"))
	}
	c = do(t, ts, "HEAD", "/healthz", "", nil)
	if c.status != 200 {
		t.Errorf("HEAD falls back to GET: %d", c.status)
	}
	c = do(t, ts, "GET", "/api/trips/x/y/z", "", nil)
	if c.status != 404 || c.body != `{"error":"not_found"}` {
		t.Errorf("catch-all: %d %s", c.status, c.body)
	}
	c = do(t, ts, "GET", "/api", "", nil)
	if c.status != 404 || !strings.HasPrefix(c.header.Get("Content-Type"), "text/html") {
		t.Errorf("/api: %d %s", c.status, c.header.Get("Content-Type"))
	}
	c = do(t, ts, "GET", "/api/auth/me/?a=1", "", nil)
	if c.status != 308 || c.header.Get("Location") != "/api/auth/me?a=1" || c.body != "/api/auth/me?a=1" {
		t.Errorf("trailing slash: %d %q %q", c.status, c.header.Get("Location"), c.body)
	}
	c = do(t, ts, "GET", "/healthz", "", nil)
	if c.body != `{"ok":true}` || c.header.Get("Cache-Control") != "no-store" ||
		!strings.Contains(c.header.Get("Content-Security-Policy"), "'strict-dynamic'") {
		t.Errorf("healthz: %s %v", c.body, c.header)
	}
	c = do(t, ts, "GET", "/api/auth/me", "", nil)
	if c.header.Get("Content-Security-Policy") != "" || c.header.Get("Cache-Control") != "no-store" ||
		c.header.Get("X-Frame-Options") != "DENY" {
		t.Errorf("api headers: %v", c.header)
	}
	// The route is registered and reaches its handler: a malformed id is Node's 400.
	c = do(t, ts, "GET", "/api/trips/abc", "", nil)
	if c.status != 400 || c.body != `{"error":"That trip ID is not valid","code":"bad_trip_id"}` {
		t.Errorf("trips route: %d %s", c.status, c.body)
	}
}

func TestJSONBody(t *testing.T) {
	cases := []struct {
		ct, body string
		ok       bool
	}{
		{"application/json", `{"a":1}`, true},
		{"Application/JSON; charset=utf-8", `{"a":1}`, true},
		{"application/json ;x", "\ufeff{}", true},
		{"application/jsonx", `{}`, false},
		{"text/plain", `{}`, false},
		{"", `{}`, false},
		{"application/json", ``, false},
		{"application/json", `null`, false},
		{"application/json", `[1]`, false},
		{"application/json", `{} {}`, false},
		{"application/json", `{"a":1}   `, true},
	}
	for _, c := range cases {
		r := httptest.NewRequest("POST", "/", strings.NewReader(c.body))
		if c.ct != "" {
			r.Header.Set("Content-Type", c.ct)
		}
		if _, ok := jsonBody(r); ok != c.ok {
			t.Errorf("%q %q: ok=%v", c.ct, c.body, ok)
		}
	}
}

func TestFailKeepsKeyOrder(t *testing.T) {
	rec := httptest.NewRecorder()
	fail(rec, apierr.RateUnavailable, 502, Field{"from", "USD"}, Field{"to", "EUR"})
	want := `{"error":"No exchange rate for that day","code":"rate_unavailable","from":"USD","to":"EUR"}`
	if rec.Code != 502 || rec.Body.String() != want || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestSameOrigin(t *testing.T) {
	s := &Server{}
	cases := []struct {
		headers map[string]string
		want    bool
	}{
		{nil, true},
		{map[string]string{"Sec-Fetch-Site": "same-site", "Origin": "https://evil.example"}, false},
		{map[string]string{"Sec-Fetch-Site": "same-site"}, false},
		{map[string]string{"Sec-Fetch-Site": "none"}, true},
		{map[string]string{"Origin": "http://example.com"}, true},
		{map[string]string{"Origin": "http://EXAMPLE.com:80"}, true},
		{map[string]string{"Origin": "https://example.com"}, false},
		{map[string]string{"Origin": "https://example.com", "X-Forwarded-Proto": "https"}, true},
		{map[string]string{"Origin": "http://malo.example", "X-Forwarded-Host": "malo.example"}, false},
		{map[string]string{"Origin": "null"}, false},
	}
	for i, c := range cases {
		r := httptest.NewRequest("POST", "http://example.com/api/auth/logout", nil)
		for k, v := range c.headers {
			r.Header.Set(k, v)
		}
		if got := s.isSameOriginMutation(r); got != c.want {
			t.Errorf("case %d: %v, want %v", i, got, c.want)
		}
	}
}

func TestRegisterWithInvitationOnAClosedInstance(t *testing.T) {
	inv := &fakeInvites{}
	ts := newTestServer(t, config.RegistrationClosed, Deps{Invites: inv})

	first := do(t, ts, "POST", "/api/auth/register", `{"email":"first@example.com","name":"First","password":"a first password"}`, nil)
	if first.status != 200 {
		t.Fatalf("the first account is always allowed: %d %s", first.status, first.body)
	}
	closed := do(t, ts, "POST", "/api/auth/register", `{"email":"b@example.com","name":"B","password":"a b password"}`, nil)
	if closed.status != 403 || !strings.Contains(closed.body, `"code":"registration_closed"`) {
		t.Fatalf("closed: %d %s", closed.status, closed.body)
	}
	invited := do(t, ts, "POST", "/api/auth/register",
		`{"email":"g@example.com","name":"Guest","password":"a guest password","inviteToken":"good"}`, nil)
	var body struct {
		User   map[string]any `json:"user"`
		TripID *string        `json:"tripId"`
	}
	if err := json.Unmarshal([]byte(invited.body), &body); err != nil || invited.status != 200 {
		t.Fatalf("invited: %d %s", invited.status, invited.body)
	}
	if body.TripID == nil || *body.TripID != "0123456789abcdef0123456789abcdef" || len(inv.redeemed) != 1 {
		t.Fatalf("not joined: %s %v", invited.body, inv.redeemed)
	}
	login := do(t, ts, "POST", "/api/auth/login", `{"email":"g@example.com","password":"a guest password","inviteToken":"bad"}`, nil)
	if login.status != 200 || !strings.HasSuffix(login.body, `"tripId":null}`) {
		t.Fatalf("login: %d %s", login.status, login.body)
	}
}
