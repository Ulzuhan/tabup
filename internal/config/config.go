// Package config reads the environment once, at start-up, with the same
// variables and the same defaults as the Node server.
//
// Node read most of these on every call; a running process never sees its
// environment change, so reading them once is the same answer. Where Node's
// parsing has a quirk that changes behaviour (an empty TABUP_SESSION_TTL_HOURS
// is one hour, not twelve), the quirk is kept: a deployment upgraded to this
// binary must behave as it did.
package config

import (
	"errors"
	"math"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Ulzuhan/tabup/internal/jsstr"
)

// RegistrationMode is how the instance handles people asking for an account.
type RegistrationMode string

const (
	RegistrationClosed   RegistrationMode = "closed"
	RegistrationApproval RegistrationMode = "approval"
	RegistrationOpen     RegistrationMode = "open"
)

// OIDC is oidcConfig() of src/lib/oidc.ts. Nil in Config when the provider is
// not (completely) configured.
type OIDC struct {
	// Issuer is the public issuer URL, without trailing slashes.
	Issuer string
	// PublicOrigin is where the browser is sent, derived from the issuer.
	PublicOrigin string
	// InternalOrigin is where this server talks to the provider.
	InternalOrigin string
	ClientID       string
	ClientSecret   string
	RedirectURI    string
}

// Config is every setting the server reads from its environment.
type Config struct {
	TripPanelOrigin string
	TripPanelKey    []byte `json:"-"`
	// Addr is HOSTNAME:PORT (defaults 0.0.0.0 and 3457, as in the image).
	Addr string
	// Port alone, for the health subcommand.
	Port string

	// Production is NODE_ENV=production, which is what made Node mark the
	// session cookie Secure. The standalone Node server forces it; the image
	// sets it explicitly.
	Production bool

	// DBPath is the absolute path of the SQLite file (TABUP_DB, default
	// data/tabup.db under the working directory).
	DBPath string
	// DataDir is TABUP_DATA_DIR resolved against the working directory, or
	// "data" when unset: the rate cache lives here.
	DataDir string
	// ReceiptsDir is <TABUP_DATA_DIR>/receipts, or data/receipts.
	ReceiptsDir string

	Registration RegistrationMode
	// SessionTTL is TABUP_SESSION_TTL_HOURS clamped to 1..24 hours.
	SessionTTL time.Duration

	// PublicHost is TABUP_PUBLIC_HOST: the host the origin check compares
	// against instead of the Host header.
	PublicHost string

	OIDC        *OIDC
	OIDCTimeout time.Duration
	// EnrollURL, AccountURL and AccountSessionURL are the validated links to
	// the provider ("" when unset or invalid).
	EnrollURL         string
	AccountURL        string
	AccountSessionURL string

	// FreeTripLimit is TABUP_FREE_TRIP_LIMIT, 0 meaning no cap.
	FreeTripLimit int

	OllamaURL  string
	OCRModel   string
	OCRTimeout time.Duration

	RateTimeout time.Duration
	// RatesURL is TABUP_RATES_URL: where Frankfurter's API lives, without the
	// trailing slash. Empty (the default) is the public one. It is there so CI
	// can serve fixed tables; https, or http only on loopback, like the other
	// URLs this server calls.
	RatesURL    string
	PushSubject string

	// FooterLinks is KAICORP_FOOTER_LINKS set to anything.
	FooterLinks bool
}

// Lookup is os.LookupEnv, replaceable in tests.
type Lookup func(string) (string, bool)

// Load reads the process environment.
func Load() (Config, error) { return LoadFrom(os.LookupEnv) }

// LoadFrom reads the environment through lookup.
func LoadFrom(lookup Lookup) (Config, error) {
	env := func(name string) string { v, _ := lookup(name); return v }
	trim := func(name string) string { return strings.TrimSpace(env(name)) }
	c := Config{}

	host := env("HOSTNAME")
	if host == "" {
		host = "0.0.0.0"
	}
	// parseInt(process.env.PORT, 10) || 3457
	c.Port = "3457"
	if p, ok := parseIntPrefix(env("PORT")); ok && p != 0 {
		c.Port = strconv.FormatInt(p, 10)
	}
	c.Addr = net.JoinHostPort(host, c.Port)
	c.Production = env("NODE_ENV") == "production"

	var err error
	if c.DBPath, err = filepath.Abs(firstNonEmpty(trim("TABUP_DB"), filepath.Join("data", "tabup.db"))); err != nil {
		return c, err
	}
	custom := trim("TABUP_DATA_DIR")
	if c.DataDir, err = filepath.Abs(firstNonEmpty(custom, "data")); err != nil {
		return c, err
	}
	c.ReceiptsDir = filepath.Join(c.DataDir, "receipts")

	c.Registration = registrationMode(env)
	c.SessionTTL = sessionTTL(lookup)
	c.PublicHost = trim("TABUP_PUBLIC_HOST")

	c.OIDC = oidcConfig(env)
	raw, file, key := trim("TABUP_TRIPPANEL_ORIGIN"), trim("TABUP_TRIPPANEL_SECRET_FILE"), trim("TABUP_TRIPPANEL_SECRET")
	if raw != "" || file != "" || key != "" {
		origin := validURL(raw, false)
		if c.OIDC == nil || origin == "" || origin != Origin(origin) || origin == Origin(c.OIDC.RedirectURI) || origin != strings.TrimRight(raw, "/") {
			return Config{}, errors.New("TripPanel requires a separate origin and account authentication")
		}
		if (file == "") == (key == "") {
			return Config{}, errors.New("configure exactly one TripPanel secret source")
		}
		if file != "" {
			b, err := os.ReadFile(file)
			if err != nil {
				return Config{}, errors.New("cannot read TABUP_TRIPPANEL_SECRET_FILE")
			}
			key = strings.TrimSpace(string(b))
		}
		if len(key) < 32 || len(key) > 256 {
			return Config{}, errors.New("invalid TripPanel secret length")
		}
		c.TripPanelOrigin, c.TripPanelKey = origin, []byte(key)
	}
	c.OIDCTimeout = msOr(env("TABUP_OIDC_TIMEOUT"), 10_000)
	c.EnrollURL = ExternalURL(env("TABUP_ENROLL_URL"))
	c.AccountURL = ExternalURL(env("TABUP_ACCOUNT_URL"))
	c.AccountSessionURL = ExternalURL(env("TABUP_ACCOUNT_SESSION_URL"))

	if raw := trim("TABUP_FREE_TRIP_LIMIT"); raw != "" {
		if n := jsstr.Number(raw); jsstr.IsInteger(n) && n > 0 && n < math.MaxInt32 {
			c.FreeTripLimit = int(n)
		}
	}

	c.OllamaURL = firstNonEmpty(trim("TABUP_OLLAMA_URL"), "http://127.0.0.1:11434")
	c.OCRModel = trim("TABUP_OCR_MODEL")
	c.OCRTimeout = msOr(env("TABUP_OCR_TIMEOUT"), 60_000)
	c.RateTimeout = msOr(env("TABUP_RATE_TIMEOUT"), 5_000)
	c.RatesURL = strings.TrimRight(ExternalURL(env("TABUP_RATES_URL")), "/")
	c.PushSubject = firstNonEmpty(trim("TABUP_PUSH_SUBJECT"), "mailto:tabup@localhost")
	c.FooterLinks = trim("KAICORP_FOOTER_LINKS") != ""
	return c, nil
}

// OIDCConfigured is oidcConfigured(): with a provider, the local sign-in
// routes answer 404 and nobody is an admin.
func (c Config) OIDCConfigured() bool { return c.OIDC != nil }

// OCRMode is ocrMode() of src/lib/receipts.ts: "off" with no model, "cloud"
// when Ollama forwards the photo to its service, "local" otherwise.
func (c Config) OCRMode() string {
	if c.OCRModel == "" {
		return "off"
	}
	m := c.OCRModel
	if strings.HasSuffix(m, "cloud") {
		rest := strings.TrimSuffix(m, "cloud")
		if rest == "" || strings.HasSuffix(rest, ":") || strings.HasSuffix(rest, "-") {
			return "cloud"
		}
	}
	return "local"
}

// registrationMode is registrationMode() of src/lib/auth.ts.
func registrationMode(env func(string) string) RegistrationMode {
	switch strings.ToLower(strings.TrimSpace(env("TABUP_REGISTRATION"))) {
	case "open":
		return RegistrationOpen
	case "approval":
		return RegistrationApproval
	case "closed":
		return RegistrationClosed
	}
	if strings.ToLower(strings.TrimSpace(env("TABUP_ALLOW_REGISTRATION"))) == "true" {
		return RegistrationOpen
	}
	return RegistrationClosed
}

// sessionTTL is `Number(process.env.TABUP_SESSION_TTL_HOURS ?? 12)` clamped to
// 1..24. `??` only replaces a missing variable, so an empty one is Number("")
// = 0, clamped to one hour.
func sessionTTL(lookup Lookup) time.Duration {
	hours := 12.0
	if raw, ok := lookup("TABUP_SESSION_TTL_HOURS"); ok {
		if n := jsstr.Number(raw); jsstr.IsFinite(n) {
			hours = math.Min(24, math.Max(1, n))
		}
	}
	return time.Duration(hours * float64(time.Hour))
}

// msOr is `Number(process.env.X || fallback)` read as milliseconds. A value
// that is not a finite, non-negative number falls back as well: Node would
// throw on the first timeout built from it.
func msOr(raw string, fallback float64) time.Duration {
	n := fallback
	if raw != "" {
		n = jsstr.Number(raw)
	}
	if !jsstr.IsFinite(n) || n < 0 {
		n = fallback
	}
	return time.Duration(n * float64(time.Millisecond))
}

// oidcConfig is oidcConfig() of src/lib/oidc.ts.
func oidcConfig(env func(string) string) *OIDC {
	clientID := strings.TrimSpace(env("TABUP_OIDC_CLIENT_ID"))
	clientSecret := strings.TrimSpace(env("TABUP_OIDC_CLIENT_SECRET"))
	issuer := validURL(env("TABUP_OIDC_ISSUER"), false)
	internalRaw := strings.TrimSpace(env("TABUP_OIDC_INTERNAL_BASE"))
	if internalRaw == "" && issuer != "" {
		internalRaw = Origin(issuer)
	}
	internal := validURL(internalRaw, true)
	redirect := validURL(env("TABUP_OIDC_REDIRECT_URI"), false)
	if clientID == "" || clientSecret == "" || issuer == "" || internal == "" || redirect == "" {
		return nil
	}
	return &OIDC{
		Issuer:         issuer,
		PublicOrigin:   Origin(issuer),
		InternalOrigin: internal,
		ClientID:       clientID,
		ClientSecret:   clientSecret,
		RedirectURI:    redirect,
	}
}

// validURL is validUrl() of src/lib/oidc.ts: https (or http on loopback, or
// anywhere when allowHTTP), no credentials, query or fragment, serialised
// and without trailing slashes. "" when invalid.
func validURL(raw string, allowHTTP bool) string {
	if raw == "" {
		return ""
	}
	u, err := parseAbsolute(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	loopback := isLoopbackHostname(u)
	if u.Scheme != "https" && !((allowHTTP || loopback) && u.Scheme == "http") {
		return ""
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	return strings.TrimRight(serialize(u), "/")
}

// ExternalURL is externalUrl() of src/lib/oidc.ts, the rule for the links
// that leave the app towards the provider (enrolment, account page). "" when
// unset or invalid.
func ExternalURL(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return ""
	}
	u, err := parseAbsolute(v)
	if err != nil {
		return ""
	}
	if u.Scheme != "https" && !(isLoopbackHostname(u) && u.Scheme == "http") {
		return ""
	}
	if u.User != nil {
		return ""
	}
	return serialize(u)
}

// Origin is `new URL(raw).origin`, or "" where JavaScript gives "null" or
// throws.
func Origin(raw string) string {
	u, err := parseAbsolute(raw)
	if err != nil {
		return ""
	}
	return originOf(u)
}

// OriginOfURL is Origin for an already parsed URL.
func OriginOfURL(u *url.URL) string { return originOf(u) }

var defaultPorts = map[string]string{"http": "80", "https": "443", "ws": "80", "wss": "443", "ftp": "21"}

func originOf(u *url.URL) string {
	scheme := strings.ToLower(u.Scheme)
	def, special := defaultPorts[scheme]
	if !special || u.Host == "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if p := u.Port(); p != "" && p != def {
		host += ":" + strings.TrimLeft(p, "0")
	}
	return scheme + "://" + host
}

// serialize approximates the WHATWG URL serialiser for the URLs this file
// handles: lower-case scheme and host, default port dropped, "/" for an empty
// path.
func serialize(u *url.URL) string {
	out := originOf(u)
	if out == "" {
		return u.String()
	}
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	out += path
	if u.RawQuery != "" {
		out += "?" + u.RawQuery
	}
	if u.Fragment != "" {
		out += "#" + u.EscapedFragment()
	}
	return out
}

func parseAbsolute(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if u.Scheme == "" || (u.Host == "" && defaultPorts[strings.ToLower(u.Scheme)] != "") {
		return nil, &url.Error{Op: "parse", URL: raw, Err: errNotAbsolute}
	}
	u.Scheme = strings.ToLower(u.Scheme)
	return u, nil
}

type absErr struct{}

func (absErr) Error() string { return "not an absolute URL" }

var errNotAbsolute = absErr{}

// isLoopbackHostname mirrors `["127.0.0.1", "localhost", "::1"].includes(url.hostname)`.
// WHATWG keeps the brackets of an IPv6 hostname, so "[::1]" never matched in
// Node, and does not match here.
func isLoopbackHostname(u *url.URL) bool {
	h := strings.ToLower(u.Hostname())
	return h == "127.0.0.1" || h == "localhost"
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// parseIntPrefix is parseInt(s, 10): leading whitespace, an optional sign,
// then as many digits as there are.
func parseIntPrefix(s string) (int64, bool) {
	s = jsstr.Trim(s)
	i := 0
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	start := i
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == start {
		return 0, false
	}
	n, err := strconv.ParseInt(s[start:i], 10, 64)
	if err != nil {
		return 0, false
	}
	if neg {
		n = -n
	}
	return n, true
}
