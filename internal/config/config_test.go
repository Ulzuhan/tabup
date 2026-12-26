package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func load(t *testing.T, env map[string]string) Config {
	t.Helper()
	c, err := LoadFrom(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestDefaults(t *testing.T) {
	c := load(t, nil)
	if c.Addr != "0.0.0.0:3457" || c.Registration != RegistrationClosed || c.SessionTTL != 12*time.Hour ||
		c.OIDC != nil || c.Production || c.FreeTripLimit != 0 || c.OCRMode() != "off" ||
		c.PushSubject != "mailto:tabup@localhost" || c.RateTimeout != 5*time.Second {
		t.Fatalf("%+v", c)
	}
}

func TestSessionTTL(t *testing.T) {
	cases := map[string]time.Duration{
		"":    time.Hour, // Number("") is 0, clamped to 1: Node's `??` only replaces a missing value
		"abc": 12 * time.Hour,
		"48":  24 * time.Hour,
		"0.5": time.Hour,
		"6":   6 * time.Hour,
		"1.5": 90 * time.Minute,
	}
	for raw, want := range cases {
		if got := load(t, map[string]string{"TABUP_SESSION_TTL_HOURS": raw}).SessionTTL; got != want {
			t.Errorf("%q: %s, want %s", raw, got, want)
		}
	}
}

func TestRegistrationMode(t *testing.T) {
	cases := []struct {
		env  map[string]string
		want RegistrationMode
	}{
		{map[string]string{"TABUP_REGISTRATION": " Open "}, RegistrationOpen},
		{map[string]string{"TABUP_REGISTRATION": "approval"}, RegistrationApproval},
		{map[string]string{"TABUP_ALLOW_REGISTRATION": "TRUE"}, RegistrationOpen},
		{map[string]string{"TABUP_REGISTRATION": "closed", "TABUP_ALLOW_REGISTRATION": "true"}, RegistrationClosed},
		{map[string]string{"TABUP_REGISTRATION": "weird"}, RegistrationClosed},
	}
	for _, c := range cases {
		if got := load(t, c.env).Registration; got != c.want {
			t.Errorf("%v: %s, want %s", c.env, got, c.want)
		}
	}
}

func TestOIDC(t *testing.T) {
	env := map[string]string{
		"TABUP_OIDC_CLIENT_ID":     "tabup",
		"TABUP_OIDC_CLIENT_SECRET": "s",
		"TABUP_OIDC_ISSUER":        "https://Auth.Example.com/application/o/tabup/",
		"TABUP_OIDC_REDIRECT_URI":  "https://tabup.example.com/api/auth/callback",
	}
	c := load(t, env)
	if c.OIDC == nil {
		t.Fatal("not configured")
	}
	if c.OIDC.Issuer != "https://auth.example.com/application/o/tabup" ||
		c.OIDC.PublicOrigin != "https://auth.example.com" || c.OIDC.InternalOrigin != "https://auth.example.com" {
		t.Fatalf("%+v", c.OIDC)
	}
	env["TABUP_OIDC_INTERNAL_BASE"] = "http://authentik-server:9000"
	if c := load(t, env); c.OIDC == nil || c.OIDC.InternalOrigin != "http://authentik-server:9000" {
		t.Fatalf("internal http on any host is allowed: %+v", c.OIDC)
	}
	env["TABUP_OIDC_ISSUER"] = "http://auth.example.com/"
	if load(t, env).OIDC != nil {
		t.Fatal("a public http issuer must be refused")
	}
	env["TABUP_OIDC_ISSUER"] = "http://localhost:9000/application/o/tabup/"
	if load(t, env).OIDC == nil {
		t.Fatal("loopback http is allowed")
	}
	env["TABUP_OIDC_ISSUER"] = "https://auth.example.com/?x=1"
	if load(t, env).OIDC != nil {
		t.Fatal("a query is refused")
	}
}

func TestTripPanelSecretSources(t *testing.T) {
	env := map[string]string{
		"TABUP_OIDC_CLIENT_ID":     "tabup",
		"TABUP_OIDC_CLIENT_SECRET": "s",
		"TABUP_OIDC_ISSUER":        "https://auth.example.com",
		"TABUP_OIDC_REDIRECT_URI":  "https://tabup.example.com/api/auth/callback",
		"TABUP_TRIPPANEL_ORIGIN":   "https://trips.example.com",
	}
	read := func() (Config, error) {
		return LoadFrom(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	}
	for _, n := range []int{0, 31, 32, 256, 257} {
		s := strings.Repeat("z", n)
		env["TABUP_TRIPPANEL_SECRET"] = " " + s + " "
		c, err := read()
		if (err == nil) != (n >= 32 && n <= 256) || (err == nil && string(c.TripPanelKey) != s) {
			t.Fatalf("incorrect key validation at %d bytes", n)
		}
	}
	p := filepath.Join(t.TempDir(), "key")
	s := strings.Repeat("a", 64)
	if err := os.WriteFile(p, []byte(s+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	env["TABUP_TRIPPANEL_SECRET_FILE"] = p
	env["TABUP_TRIPPANEL_SECRET"] = s
	if _, err := read(); err == nil {
		t.Fatal("ambiguous configuration")
	}
	delete(env, "TABUP_TRIPPANEL_SECRET")
	if c, err := read(); err != nil || string(c.TripPanelKey) != s {
		t.Fatal("cannot read secret from file")
	}
	delete(env, "TABUP_TRIPPANEL_SECRET_FILE")
	delete(env, "TABUP_TRIPPANEL_ORIGIN")
	env["TABUP_TRIPPANEL_SECRET"] = s
	if _, err := read(); err == nil {
		t.Fatal("missing origin")
	}
}

func TestExternalURL(t *testing.T) {
	cases := map[string]string{
		"":                                    "",
		"https://auth.example.com":            "https://auth.example.com/",
		"https://auth.example.com/if/flow/x/": "https://auth.example.com/if/flow/x/",
		"http://auth.example.com/":            "",
		"http://127.0.0.1:9000/x":             "http://127.0.0.1:9000/x",
		"https://u:p@auth.example.com/":       "",
		"not a url":                           "",
	}
	for in, want := range cases {
		if got := ExternalURL(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestRatesURL(t *testing.T) {
	cases := map[string]string{
		"":                               "", // the public API
		"https://rates.example.com/v1/":  "https://rates.example.com/v1",
		"https://rates.example.com":      "https://rates.example.com",
		"http://127.0.0.1:18765/v1":      "http://127.0.0.1:18765/v1",
		"http://rates.example.com/v1":    "", // http only on loopback
		"https://u:p@rates.example.com/": "",
		"not a url":                      "",
	}
	for in, want := range cases {
		if got := load(t, map[string]string{"TABUP_RATES_URL": in}).RatesURL; got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if got := load(t, nil).RatesURL; got != "" {
		t.Errorf("unset: %q", got)
	}
}

func TestOCRMode(t *testing.T) {
	cases := map[string]string{"": "off", "gemma4:e2b": "local", "qwen3.5:397b-cloud": "cloud", "x:cloud": "cloud", "cloud": "cloud", "mycloud": "local"}
	for model, want := range cases {
		if got := (Config{OCRModel: model}).OCRMode(); got != want {
			t.Errorf("%q: %s, want %s", model, got, want)
		}
	}
}

func TestFreeTripLimitAndPort(t *testing.T) {
	c := load(t, map[string]string{"TABUP_FREE_TRIP_LIMIT": "3", "PORT": "3910abc", "HOSTNAME": "127.0.0.1"})
	if c.FreeTripLimit != 3 || c.Addr != "127.0.0.1:3910" {
		t.Fatalf("%d %s", c.FreeTripLimit, c.Addr)
	}
	for _, raw := range []string{"0", "-1", "2.5", "x"} {
		if n := load(t, map[string]string{"TABUP_FREE_TRIP_LIMIT": raw}).FreeTripLimit; n != 0 {
			t.Errorf("%q: %d", raw, n)
		}
	}
}
