package httpapi

import (
	"context"
	"io"
	"log"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Ulzuhan/tabup/internal/auth"
	"github.com/Ulzuhan/tabup/internal/config"
	"github.com/Ulzuhan/tabup/internal/db"
	"github.com/Ulzuhan/tabup/internal/web"
)

// The pages, checked the way the HTTP suites and a browser see them: status,
// Location, and what the HTML says before any JavaScript runs.

type pagesInvites struct{}

func (pagesInvites) Read(_ context.Context, token string) (*InviteDetails, error) {
	seat := "carla"
	switch token {
	case "group-link":
		return &InviteDetails{TripID: "0123456789abcdef0123456789abcdef", TripName: `Cena <b>&"Roma"`}, nil
	case "seat-link":
		return &InviteDetails{TripID: "0123456789abcdef0123456789abcdef", TripName: "Cena", MemberName: &seat}, nil
	}
	return nil, nil
}

func (pagesInvites) Redeem(context.Context, string, *auth.User) (*RedeemedInvite, error) {
	return nil, nil
}

func pagesServer(t *testing.T, cfg config.Config) *httptest.Server {
	t.Helper()
	sqlDB, err := db.Open(filepath.Join(t.TempDir(), "tabup.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	if err := db.Migrate(context.Background(), sqlDB, nil); err != nil {
		t.Fatal(err)
	}
	if cfg.Registration == "" {
		cfg.Registration = config.RegistrationOpen
	}
	s, err := New(Options{
		Config: cfg,
		DB:     sqlDB,
		Auth:   auth.New(sqlDB, auth.Options{Registration: cfg.Registration, OIDCConfigured: cfg.OIDCConfigured()}),
		Deps:   Deps{Invites: pagesInvites{}},
		Logger: log.New(io.Discard, "", 0),
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	return ts
}

var pagesProvider = config.Config{
	OIDC: &config.OIDC{
		Issuer: "https://idp.example.invalid/application/o/tabup", PublicOrigin: "https://idp.example.invalid",
		InternalOrigin: "https://idp.example.invalid", ClientID: "tabup", ClientSecret: "secret",
		RedirectURI: "https://tabup.example.invalid/api/auth/callback",
	},
	EnrollURL:         "https://idp.example.invalid/if/flow/enroll/",
	AccountSessionURL: "https://idp.example.invalid/api/session",
}

// signUp registers an account (local mode) and returns its session cookie.
func signUp(t *testing.T, ts *httptest.Server, email, name string) string {
	t.Helper()
	c := do(t, ts, "POST", "/api/auth/register",
		`{"email":"`+email+`","name":"`+name+`","password":"a long enough password"}`, nil)
	if c.status != 200 {
		t.Fatalf("register %s: %d %s", email, c.status, c.body)
	}
	cookie, _, _ := strings.Cut(c.header.Get("Set-Cookie"), ";")
	return cookie
}

func page(t *testing.T, ts *httptest.Server, path, cookie string) call {
	t.Helper()
	headers := map[string]string{}
	if cookie != "" {
		headers["Cookie"] = cookie
	}
	return do(t, ts, "GET", path, "", headers)
}

func TestPagesLandmarksAndLanguage(t *testing.T) {
	ts := pagesServer(t, config.Config{})
	owner := signUp(t, ts, "ana@example.com", "Ana")
	for _, path := range []string{"/", "/login", "/recurring"} {
		c := page(t, ts, path, owner)
		if path == "/login" {
			c = page(t, ts, path, "")
		}
		if c.status != 200 || !strings.Contains(c.body, "<main") || !strings.Contains(c.body, "<h1") {
			t.Errorf("%s: %d, landmarks missing", path, c.status)
		}
		if c.header.Get("Cache-Control") != pagesHTMLCache || c.header.Get("Content-Type") != "text/html; charset=utf-8" {
			t.Errorf("%s headers: %v", path, c.header)
		}
	}
	c := page(t, ts, "/login", "tabup_locale=es; tabup_theme=light")
	if !strings.Contains(c.body, `<html lang="es" data-theme="light" class="h-full antialiased kc-light" data-kc-host="tabup">`) {
		t.Errorf("language and theme from cookies: %.200s", c.body)
	}
	c = page(t, ts, "/login", "tabup_locale=xx; tabup_theme=blue")
	if !strings.Contains(c.body, `<html lang="en" class="h-full antialiased" data-kc-host="tabup">`) {
		t.Errorf("unknown cookies fall back: %.200s", c.body)
	}
}

func TestPagesNonceOnTheOnlyScript(t *testing.T) {
	ts := pagesServer(t, config.Config{})
	c := page(t, ts, "/", "")
	csp := c.header.Get("Content-Security-Policy")
	nonce := regexp.MustCompile(`'nonce-([^']+)'`).FindStringSubmatch(csp)
	if nonce == nil {
		t.Fatalf("no nonce in %q", csp)
	}
	for _, tag := range regexp.MustCompile(`<script[^>]*>`).FindAllString(c.body, -1) {
		if !strings.Contains(tag, `nonce="`+nonce[1]+`"`) {
			t.Errorf("script without this response's nonce: %s", tag)
		}
	}
	// No inline script at all: everything the browser runs is a file of the build.
	if regexp.MustCompile(`<script[^>]*>[^<]+</script>`).MatchString(c.body) {
		t.Error("inline script in the document")
	}
}

func TestPagesLoginAndRedirects(t *testing.T) {
	ts := pagesServer(t, config.Config{})
	owner := signUp(t, ts, "ana@example.com", "Ana")

	cases := []struct {
		path, cookie string
		status       int
		location     string
	}{
		{"/login", "", 200, ""},
		{"/login?next=/trip/abc", owner, 307, "/trip/abc"},
		{"/login?next=//evil.example", owner, 307, "/"},
		{"/login?next=/%5Cevil.example", owner, 307, "/"},
		{"/settings", "", 307, "/login?next=%2Fsettings"},
		{"/settings", owner, 200, ""},
		{"/?sso=1", owner, 307, "/"},
		{"/?sso=1", "", 200, ""},
		{"/reset/whatever", "", 200, ""},
	}
	for _, c := range cases {
		got := page(t, ts, c.path, c.cookie)
		if got.status != c.status || got.header.Get("Location") != c.location {
			t.Errorf("%s: %d %q, want %d %q", c.path, got.status, got.header.Get("Location"), c.status, c.location)
		}
	}

	oidc := pagesServer(t, pagesProvider)
	for _, c := range []struct{ path, location string }{
		{"/login?next=/trip/x", "/api/auth/oidc?next=%2Ftrip%2Fx"},
		{"/login", "/api/auth/oidc?next=%2F"},
		{"/?sso=1", "/api/auth/oidc"},
		{"/reset/abc", "/login"},
	} {
		got := page(t, oidc, c.path, "")
		if got.status != 307 || got.header.Get("Location") != c.location {
			t.Errorf("provider %s: %d %q", c.path, got.status, got.header.Get("Location"))
		}
	}
}

func TestPagesAdminIsADoor(t *testing.T) {
	ts := pagesServer(t, config.Config{})
	admin := signUp(t, ts, "first@example.com", "First") // the first account administers
	other := signUp(t, ts, "second@example.com", "Second")
	if c := page(t, ts, "/admin", admin); c.status != 200 {
		t.Errorf("admin: %d", c.status)
	}
	for name, cookie := range map[string]string{"another account": other, "a stranger": ""} {
		c := page(t, ts, "/admin", cookie)
		if c.status != 404 || !strings.Contains(c.body, `<meta name="robots" content="noindex">`) {
			t.Errorf("%s: %d", name, c.status)
		}
	}
	if c := page(t, ts, "/trip/0123456789abcdef0123456789abcdef/print", other); c.status != 404 {
		t.Errorf("print of a trip nobody shared: %d", c.status)
	}
	if c := page(t, ts, "/trip/nonsense/print", other); c.status != 404 {
		t.Errorf("print of a malformed id: %d", c.status)
	}
}

func TestPagesJoin(t *testing.T) {
	local := pagesServer(t, config.Config{})

	c := page(t, local, "/join/group-link", "")
	if c.status != 200 ||
		!strings.Contains(c.body, "Cena &lt;b&gt;&amp;&#34;Roma&#34;") ||
		!strings.Contains(c.body, `type="password"`) ||
		strings.Contains(c.body, "/api/auth/oidc") ||
		!strings.Contains(c.body, `<meta name="robots" content="noindex, nofollow">`) {
		t.Errorf("local join: %d\n%s", c.status, c.body)
	}
	if !strings.Contains(c.body, `<form class="space-y-4" method="post">`) {
		t.Error("the form must not GET the password into the address bar without JavaScript")
	}

	guest := signUp(t, local, "guest@example.com", "Guest")
	c = page(t, local, "/join/seat-link", guest)
	if !strings.Contains(c.body, "Join Cena. Your place, “carla”, is already saved.") ||
		!strings.Contains(c.body, "Join as Guest") || strings.Contains(c.body, `type="password"`) {
		t.Errorf("signed-in join:\n%s", c.body)
	}

	provider := pagesServer(t, pagesProvider)
	c = page(t, provider, "/join/seat-link", "")
	if !strings.Contains(c.body, `href="/api/auth/oidc?next=%2Fjoin%2Fseat-link"`) ||
		!strings.Contains(c.body, `href="https://idp.example.invalid/if/flow/enroll/"`) ||
		!strings.Contains(c.body, "carla") || strings.Contains(c.body, `type="password"`) ||
		regexp.MustCompile(`\{(trip|name)\}`).MatchString(c.body) {
		t.Errorf("provider join:\n%s", c.body)
	}

	c = page(t, provider, "/join/unknown", "")
	if c.status != 200 || strings.Contains(c.body, "Cena") || strings.Contains(c.body, "/api/auth/oidc") ||
		!strings.Contains(c.body, "This invitation is no longer valid") {
		t.Errorf("unknown token:\n%s", c.body)
	}
}

func TestPagesLanding(t *testing.T) {
	local := pagesServer(t, config.Config{})
	c := page(t, local, "/", "")
	if !strings.Contains(c.body, `href="/login?new=1"`) || strings.Contains(c.body, "Already have an account?") {
		t.Errorf("local landing:\n%s", c.body)
	}

	provider := pagesServer(t, pagesProvider)
	c = page(t, provider, "/", "tabup_locale=es")
	if !strings.Contains(c.body, `href="https://idp.example.invalid/if/flow/enroll/"`) ||
		!strings.Contains(c.body, "¿Ya tienes cuenta?") || !strings.Contains(c.body, "246,80\u00a0€") ||
		!strings.Contains(c.body, `data-session-url="https://idp.example.invalid/api/session"`) {
		t.Errorf("provider landing:\n%s", c.body)
	}

	noEnroll := pagesProvider
	noEnroll.EnrollURL = ""
	c = page(t, pagesServer(t, noEnroll), "/", "")
	if strings.Contains(c.body, "/if/flow/enroll/") || !strings.Contains(c.body, `href="/login"`) {
		t.Errorf("landing without enrolment:\n%s", c.body)
	}
}

func TestPagesSessionReachesTheBrowser(t *testing.T) {
	ts := pagesServer(t, config.Config{})
	owner := signUp(t, ts, "ana@example.com", "Ana <Admin>")
	c := page(t, ts, "/recurring", owner)
	// The header draws the account before React loads, and the page gets the
	// same session the layout used to resolve: publicUser plus admin.
	if !strings.Contains(c.body, `<span class="hidden max-w-28 truncate text-sm sm:inline">Ana &lt;Admin&gt;</span>`) {
		t.Errorf("account button:\n%s", c.body)
	}
	session := regexp.MustCompile(`data-session="([^"]*)"`).FindStringSubmatch(c.body)
	if session == nil || !strings.Contains(session[1], "&#34;admin&#34;:true") ||
		!strings.Contains(session[1], "&#34;email&#34;:&#34;ana@example.com&#34;") {
		t.Errorf("data-session: %v", session)
	}
}

func TestPagesMetadataRoutes(t *testing.T) {
	ts := pagesServer(t, config.Config{})
	c := page(t, ts, "/robots.txt", "")
	want := "User-Agent: *\nAllow: /\nDisallow: /join/\nDisallow: /reset/\nDisallow: /trip/\nDisallow: /admin\nDisallow: /api/\nDisallow: /recurring\nDisallow: /settings\n\n"
	if c.body != want || c.header.Get("Content-Type") != "text/plain" ||
		c.header.Get("Cache-Control") != "public, max-age=0, must-revalidate" {
		t.Errorf("robots: %q %v", c.body, c.header)
	}
	c = page(t, ts, "/sitemap.xml", "")
	if c.body != "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<urlset xmlns=\"http://www.sitemaps.org/schemas/sitemap/0.9\">\n</urlset>\n" {
		t.Errorf("empty sitemap: %q", c.body)
	}

	public := pagesServer(t, config.Config{PublicHost: "tabup.example.com"})
	c = page(t, public, "/robots.txt", "")
	if !strings.HasSuffix(c.body, "\n\nHost: https://tabup.example.com\nSitemap: https://tabup.example.com/sitemap.xml\n") {
		t.Errorf("robots with a host: %q", c.body)
	}
	c = page(t, public, "/sitemap.xml", "")
	if !strings.Contains(c.body, "<url>\n<loc>https://tabup.example.com/</loc>\n<changefreq>monthly</changefreq>\n<priority>1</priority>\n</url>\n</urlset>\n") {
		t.Errorf("sitemap with a host: %q", c.body)
	}
	c = page(t, public, "/", "")
	if !strings.Contains(c.body, `<link rel="canonical" href="https://tabup.example.com">`) ||
		!strings.Contains(c.body, `<meta property="og:image" content="https://tabup.example.com/og.jpg">`) {
		t.Error("canonical and OpenGraph image with a public host")
	}

	c = page(t, ts, "/manifest.webmanifest", "")
	if c.body != pagesManifestJSON || c.header.Get("Content-Type") != "application/manifest+json" {
		t.Errorf("manifest: %q", c.body)
	}
}

func TestPagesNotFoundAndStatic(t *testing.T) {
	ts := pagesServer(t, config.Config{})
	for _, path := range []string{"/nope", "/.vite/manifest.json", "/assets", "/api"} {
		c := page(t, ts, path, "")
		if c.status != 404 || !strings.HasPrefix(c.header.Get("Content-Type"), "text/html") {
			t.Errorf("%s: %d %s", path, c.status, c.header.Get("Content-Type"))
		}
	}
	if c := do(t, ts, "POST", "/nope", "", nil); c.status != 404 {
		t.Errorf("POST to nowhere: %d", c.status)
	}

	assets, err := web.LoadAssets()
	if err != nil || assets.Script == "" {
		t.Skip("no Vite build embedded (npm run build): static files not checked")
	}
	c := page(t, ts, assets.Script, "")
	if c.status != 200 || c.header.Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		!strings.Contains(c.header.Get("Content-Type"), "javascript") {
		t.Errorf("%s: %d %v", assets.Script, c.status, c.header)
	}
	worker := page(t, ts, "/sw.js", "")
	if worker.status != 200 || worker.header.Get("Cache-Control") != "no-store, max-age=0, must-revalidate" || worker.header.Get("CDN-Cache-Control") != "no-store" || worker.header.Get("Cloudflare-CDN-Cache-Control") != "no-store" {
		t.Errorf("worker cache policy: %d %v", worker.status, worker.header)
	}
	for _, path := range []string{"/icon-192.png", "/og.jpg", "/favicon.ico", "/kaicorp-mark.png"} {
		c := page(t, ts, path, "")
		if c.status != 200 || c.header.Get("Cache-Control") != "public, max-age=3600" {
			t.Errorf("%s: %d %q", path, c.status, c.header.Get("Cache-Control"))
		}
	}
	c = page(t, ts, "/", "")
	for _, css := range assets.Styles {
		if !strings.Contains(c.body, `<link rel="stylesheet" href="`+css+`">`) {
			t.Errorf("stylesheet %s not linked", css)
		}
	}
	if c := do(t, ts, "POST", "/icon-192.png", "", nil); c.status != 404 {
		t.Errorf("POST to a static file: %d", c.status)
	}
}

func TestPagesEncodeURIComponent(t *testing.T) {
	for in, want := range map[string]string{
		"/join/abc-_.~":  "%2Fjoin%2Fabc-_.~",
		"/a b?c=d&e":     "%2Fa%20b%3Fc%3Dd%26e",
		"!*'()":          "!*'()",
		"ñ€":             "%C3%B1%E2%82%AC",
		"/trip/x#frag+1": "%2Ftrip%2Fx%23frag%2B1",
	} {
		if got := pagesEncodeURIComponent(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestTabUpLanguages(t *testing.T) {
	ts := pagesServer(t, config.Config{})
	for lang, heading := range map[string]string{"es": "Comparte gastos.", "en": "Split expenses.", "fr": "Partagez les frais.", "de": "Kosten teilen."} {
		c := page(t, ts, "/?lang="+lang, "tabup_locale=es")
		if !strings.Contains(c.body, `<html lang="`+lang+`"`) || !strings.Contains(c.body, heading) {
			t.Errorf("home page in %s", lang)
		}
		c = page(t, ts, "/login", "tabup_locale="+lang)
		if !strings.Contains(c.body, `<html lang="`+lang+`"`) {
			t.Errorf("locale cookie for %s", lang)
		}
	}
}
