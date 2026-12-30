package httpapi

// The identity domain: the OIDC flow (src/lib/oidc.ts, /api/auth/oidc,
// /api/auth/callback), back-channel logout (src/lib/backchannel.ts,
// /api/auth/backchannel-logout), here; password-reset links
// (/api/auth/reset) and the admin API (/api/admin/users, /api/admin/errors)
// in identity_admin.go.
//
// Talking to the provider is internal/oidc; the account logic is
// internal/auth (LinkOrCreateFromIdentity, the reset links, approvals) and
// the error log internal/errlog.
//
// This domain also provides the SessionEnder of deps.go: NewSessionEnder,
// wired in cmd/tabup/main.go and used by POST /api/auth/logout.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Ulzuhan/tabup/internal/auth"
	"github.com/Ulzuhan/tabup/internal/config"
	"github.com/Ulzuhan/tabup/internal/oidc"
)

// identityState is the identity domain's state on the Server.
type identityState struct {
	// oidc holds the discovery, JWKS and replay caches. One per process,
	// like the module-level caches of the Node files.
	oidc *oidc.Client
}

// initIdentity runs once in New, before any route is served. The provider
// client is the SessionEnder's when main wired NewSessionEnder for this same
// provider, so the logout route and the sign-in routes share one discovery
// cache, as they shared one module in Node.
func (s *Server) initIdentity() error {
	if c, ok := s.deps.SessionEnder.(*oidc.Client); ok && c.Config() == s.cfg.OIDC {
		s.identity.oidc = c
		return nil
	}
	s.identity.oidc = oidc.NewClient(s.cfg.OIDC, s.cfg.OIDCTimeout)
	return nil
}

// NewSessionEnder is the identity line of the deps block in cmd/tabup/main.go:
// endSessionUrl() against the configured provider ("" without one).
func NewSessionEnder(cfg config.Config) SessionEnder {
	return oidc.NewClient(cfg.OIDC, cfg.OIDCTimeout)
}

const (
	// oidcCookie carries the PKCE verifier, the anti-CSRF state and where to
	// return between /api/auth/oidc and /api/auth/callback. A cookie because
	// there is no session yet to hang it on.
	oidcCookie       = "tabup_oidc"
	oidcCookieMaxAge = 10 * 60
	// clearOIDCCookie is `res.cookies.delete("tabup_oidc")`.
	clearOIDCCookie = oidcCookie + "=; Path=/; Expires=Thu, 01 Jan 1970 00:00:00 GMT"
)

// setOIDCCookie writes the cookie as Next's ResponseCookies serialised it:
// value through encodeURIComponent, then Path, Expires, Max-Age, Secure,
// HttpOnly and a lower-case SameSite=lax ("strict" would not survive the
// trip back from the provider, a cross-site navigation).
func (s *Server) setOIDCCookie(w http.ResponseWriter, value string) {
	expires := time.Now().Add(oidcCookieMaxAge * time.Second).UTC().Format(http.TimeFormat)
	secure := ""
	if s.cfg.Production {
		secure = "; Secure"
	}
	w.Header().Add("Set-Cookie", oidcCookie+"="+encodeURIComponent(value)+
		"; Path=/; Expires="+expires+"; Max-Age=600"+secure+"; HttpOnly; SameSite=lax")
}

// redirectRelative is `new NextResponse(null, {status, headers: {Location}})`:
// no body, and a RELATIVE Location that the browser resolves against where
// it already is (behind the tunnel, over Tailscale, on localhost alike).
// A target that is not a ByteString threw in Node: an empty 500.
func (s *Server) redirectRelative(w http.ResponseWriter, r *http.Request, status int, target string) {
	location, err := headerByteString(target)
	if err != nil {
		w.Header().Del("Set-Cookie") // a thrown handler sent none
		s.internalError(w, r, err)
		return
	}
	w.Header().Set("Location", location)
	w.WriteHeader(status)
}

// oidcStart is GET /api/auth/oidc: starts signing in against the provider.
func (s *Server) oidcStart(w http.ResponseWriter, r *http.Request) {
	raw, ok := oidc.ParseQuery(r.URL.RawQuery).Get("next")
	if !ok {
		raw = "/"
	}
	next := oidc.SafeNext(raw)

	user, ok := s.currentUser(w, r)
	if !ok {
		return
	}
	if user != nil {
		s.redirectRelative(w, r, http.StatusFound, next)
		return
	}

	if !s.identity.oidc.Configured() {
		writeJSON(w, http.StatusServiceUnavailable,
			orderedObject{{"error", "Sign-in is not configured on this instance"}})
		return
	}

	verifier := oidc.NewVerifier()
	state := oidc.NewVerifier()
	target, err := s.identity.oidc.AuthorizeURL(r.Context(), state, oidc.ChallengeFor(verifier))
	if err != nil {
		// Discovery failed and nothing was remembered: Node did not catch it.
		s.internalError(w, r, err)
		return
	}

	// NextResponse.redirect(url): 307, absolute Location, no body.
	w.Header().Set("Location", target)
	s.setOIDCCookie(w, `{"verifier":`+jsonStringify(verifier)+`,"state":`+jsonStringify(state)+
		`,"next":`+jsonStringify(next)+`}`)
	w.WriteHeader(http.StatusTemporaryRedirect)
}

// oidcCallback is GET /api/auth/callback: the trip back from the provider.
// It redeems the code for an identity, mirrors it locally and opens the
// session. Anything that does not add up lands on "/?error=signin" without
// one, and without detail: whoever arrives here with invented parameters has
// not earned the hint.
func (s *Server) oidcCallback(w http.ResponseWriter, r *http.Request) {
	if !s.identity.oidc.Configured() {
		s.redirectRelative(w, r, http.StatusFound, "/")
		return
	}
	ctx := r.Context()
	params := oidc.ParseQuery(r.URL.RawQuery)
	code, _ := params.Get("code")
	state, _ := params.Get("state")

	// `raw ? JSON.parse(raw) : {}`, a parse failure being {} as well.
	stored := map[string]any{}
	storedNull := false
	if raw := auth.CookieValue(r, oidcCookie); raw != "" {
		var parsed any
		if err := json.Unmarshal([]byte(raw), &parsed); err == nil {
			if parsed == nil {
				storedNull = true
			} else if m, ok := parsed.(map[string]any); ok {
				stored = m
			}
		}
	}

	fail := func() {
		w.Header().Add("Set-Cookie", clearOIDCCookie)
		s.redirectRelative(w, r, http.StatusFound, "/?error=signin")
	}

	// The state has to be the one we issued: it is what stops somebody
	// from making us sign in with THEIR code.
	if code == "" || state == "" {
		fail()
		return
	}
	if storedNull {
		// `null.state` threw in Node.
		s.internalError(w, r, errors.New("TypeError: Cannot read properties of null (reading 'state')"))
		return
	}
	storedState, isString := stored["state"].(string)
	if !isString || storedState == "" || !jsTruthy(stored["verifier"]) || state != storedState {
		fail()
		return
	}

	identity, err := s.identity.oidc.ExchangeCode(ctx, code, jsStringOrEmpty(stored["verifier"]))
	if err == nil {
		ok, checkErr := s.auth.AuthorizeOIDC(ctx, identity.Sub, identity.SID)
		if checkErr != nil {
			w.Header().Add("Set-Cookie", clearOIDCCookie)
			s.internalError(w, r, checkErr)
			return
		}
		if !ok {
			fail()
			return
		}
	}
	var user *auth.User
	if err == nil {
		user, err = s.auth.LinkOrCreateFromIdentity(ctx, auth.Identity{
			Sub: identity.Sub, Email: identity.Email, Name: identity.Name, EmailVerified: identity.EmailVerified,
		})
	}
	if err == nil {
		// The response's own cookie first, then the session cookie: the order
		// in which Next merged `cookies()` into the response.
		w.Header().Add("Set-Cookie", clearOIDCCookie)
		if err = s.auth.CreateOIDCSession(ctx, w, user.ID, identity.SID); err != nil {
			s.logger.Printf("[oidc callback] %v", err)
			s.redirectRelative(w, r, http.StatusFound, "/?error=signin")
			return
		}
	}
	if err != nil {
		s.logger.Printf("[oidc callback] %v", err)
		fail()
		return
	}

	// safeNext(stored.next), outside Node's try: a non-string threw.
	next := "/"
	if raw := stored["next"]; jsTruthy(raw) {
		text, ok := raw.(string)
		if !ok {
			w.Header().Del("Set-Cookie")
			s.internalError(w, r, errors.New("TypeError: raw.replace is not a function"))
			return
		}
		next = oidc.SafeNext(text)
	}
	s.redirectRelative(w, r, http.StatusFound, next)
}

// logoutBodyLimit: a logout token is a few hundred bytes. This endpoint is
// public and unauthenticated by necessity, so what it reads is bounded, by
// the declared length AND by what actually arrives.
const logoutBodyLimit = 16 * 1024

// backchannelLogout is POST /api/auth/backchannel-logout, called by the
// PROVIDER, server to server: no cookies, no CSRF, no origin to check. The
// signature of the logout token is the only authentication.
//
// Every session of that person ends, not only the one the `sid` names: the
// notice comes from taking somebody's access away. 200 when handled, 400 for
// a token not to be believed (never 401/403, which providers retry forever),
// 503 when the provider could not be asked to check it (worth a retry).
func (s *Server) backchannelLogout(w http.ResponseWriter, r *http.Request) {
	if !s.identity.oidc.Configured() {
		writeJSON(w, http.StatusNotFound, orderedObject{{"error", "not_configured"}})
		return
	}
	contentType := strings.Join(r.Header.Values("Content-Type"), ", ")
	if !strings.Contains(contentType, "application/x-www-form-urlencoded") {
		writeJSON(w, http.StatusBadRequest, orderedObject{{"error", "unsupported_media_type"}})
		return
	}
	if r.ContentLength > logoutBodyLimit {
		writeJSON(w, http.StatusRequestEntityTooLarge, orderedObject{{"error", "payload_too_large"}})
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, logoutBodyLimit+1))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if len(raw) > logoutBodyLimit {
		writeJSON(w, http.StatusRequestEntityTooLarge, orderedObject{{"error", "payload_too_large"}})
		return
	}

	token, _ := oidc.NewSearchParams(oidc.ValidUTF8(raw)).Get("logout_token")
	if token == "" {
		writeJSON(w, http.StatusBadRequest, orderedObject{{"error", "missing logout_token"}})
		return
	}

	notice, err := s.identity.oidc.VerifyLogout(r.Context(), token)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, orderedObject{{"error", "verification unavailable"}})
		return
	}
	if notice == nil {
		writeJSON(w, http.StatusBadRequest, orderedObject{{"error", "invalid logout_token"}})
		return
	}

	// Without a `sub` there is nobody to sign out (the `sid` is the
	// provider's and is not kept here): still 200, nothing to retry.
	if notice.Sub != "" {
		var userID string
		err := s.db.QueryRowContext(r.Context(), "SELECT id FROM users WHERE oidc_sub = ?", notice.Sub).Scan(&userID)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			s.internalError(w, r, err)
			return
		default:
			if err := s.auth.DestroyAllSessions(r.Context(), userID); err != nil {
				s.internalError(w, r, err)
				return
			}
		}
	}
	writeJSON(w, http.StatusOK, orderedObject{{"ok", true}})
}
