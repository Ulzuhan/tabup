package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

// securityHeaders are the `headers()` of next.config.ts, on every response.
// None of them fixes a bug; they bound what one would be worth.
var securityHeaders = [][2]string{
	{"X-Frame-Options", "DENY"},
	{"X-Content-Type-Options", "nosniff"},
	// An invitation is a token in the path: a referrer must not carry it off.
	{"Referrer-Policy", "strict-origin-when-cross-origin"},
	// Camera stays: a receipt is photographed from this page.
	{"Permissions-Policy", "camera=(self), geolocation=(), microphone=(), payment=(), usb=()"},
}

// cspExcluded is the matcher of src/proxy.ts, inverted: the paths that get no
// Content-Security-Policy. path-to-regexp matches case-insensitively.
var cspExcluded = regexp.MustCompile(
	`(?i)^/(?:api|_next/static|_next/image|favicon.ico|.*\.(?:png|jpg|jpeg|gif|webp|svg|ico|woff2?)$)`)

type nonceKey struct{}

// Nonce is the CSP nonce of this request, for the `nonce` attribute of every
// inline <script> a page renders. "" outside the server's middleware.
func Nonce(r *http.Request) string {
	n, _ := r.Context().Value(nonceKey{}).(string)
	return n
}

// newNonce is what src/proxy.ts makes: base64 of a random UUID string.
func newNonce() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	uuid := fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
	return base64.StdEncoding.EncodeToString([]byte(uuid)), nil
}

// csp is the policy of src/proxy.ts. connect-src adds the provider's account
// session origin when OIDC is configured. ('unsafe-eval' was only for
// `next dev`; nothing here evaluates code.)
func (s *Server) csp(nonce string) string {
	connect := "connect-src 'self'"
	if s.cfg.OIDCConfigured() {
		if origin := originOrEmpty(s.cfg.AccountSessionURL); origin != "" {
			connect += " " + origin
		}
	}
	return strings.Join([]string{
		"default-src 'self'",
		"script-src 'self' 'nonce-" + nonce + "' 'strict-dynamic'",
		// Component style attributes still need this; script execution does not.
		"style-src 'self' 'unsafe-inline'",
		"img-src 'self' data: blob:",
		"font-src 'self'",
		connect,
		"worker-src 'self'",
		"manifest-src 'self'",
		"object-src 'none'",
		"base-uri 'self'",
		"form-action 'self'",
		"frame-ancestors 'none'",
	}, "; ")
}

// wantsCSP is the matcher of src/proxy.ts: every path but the API and static
// files, and not on prefetches.
func wantsCSP(r *http.Request) bool {
	if cspExcluded.MatchString(r.URL.Path) {
		return false
	}
	if _, ok := r.Header["Next-Router-Prefetch"]; ok {
		return false
	}
	if r.Header.Get("Purpose") == "prefetch" {
		return false
	}
	return true
}

// isAPI is every path under /api, where responses are never cached.
func isAPI(path string) bool { return path == "/api" || strings.HasPrefix(path, "/api/") }

// redirectTrailingSlash is Next's default `trailingSlash: false`: any path
// but "/" that ends in a slash is answered with a 308 to the same path
// without it, the query kept, and the target as the body.
func redirectTrailingSlash(w http.ResponseWriter, r *http.Request) bool {
	p := r.URL.Path
	if p == "/" || !strings.HasSuffix(p, "/") {
		return false
	}
	target := strings.TrimRight(r.URL.EscapedPath(), "/")
	if target == "" {
		target = "/"
	}
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	h := w.Header()
	h.Set("Location", target)
	h.Set("Refresh", "0;url="+target)
	h["Content-Type"] = nil // as Next: no content type on the redirect
	w.WriteHeader(http.StatusPermanentRedirect)
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(target))
	}
	return true
}

// serve is the middleware chain around the router: nonce, headers, the
// trailing-slash redirect, then the routes.
func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	nonce, err := newNonce()
	if err != nil {
		s.logger.Printf("[tabup] nonce: %v", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	r = r.WithContext(context.WithValue(r.Context(), nonceKey{}, nonce))

	h := w.Header()
	for _, kv := range securityHeaders {
		h.Set(kv[0], kv[1])
	}
	if redirectTrailingSlash(w, r) {
		return
	}
	if wantsCSP(r) {
		h.Set("Content-Security-Policy", s.csp(nonce))
	}
	if isAPI(r.URL.Path) {
		// A handler that wants caching (receipt photos) sets its own.
		h.Set("Cache-Control", "no-store")
	}
	s.mux.ServeHTTP(w, r)
}
