package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// HashToken is what the database stores instead of a token: the sha256 hex of
// the token string. Sessions and password-reset links both use it.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// NewToken is randomBytes(32).toString("base64url").
func NewToken() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Sprintf("crypto/rand: %v", err))
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// CreateSession is createSession(): a new row in `sessions` and the cookie.
//
// The Set-Cookie header is written by hand so that it is the same text the
// Node server sends (attribute order and the lower-case "lax"):
//
//	tabup_session=<token>; Path=/; Expires=<date>; Max-Age=<s>; Secure; HttpOnly; SameSite=lax
//
// httpOnly keeps it away from scripts; SameSite=lax stops it riding on
// cross-site POSTs. There is no sliding renewal: a session that renews itself
// never expires.
func (s *Service) CreateSession(ctx context.Context, w http.ResponseWriter, userID string) error {
	token := NewToken()
	now := s.nowMS()
	ttlMS := s.opts.SessionTTL.Milliseconds()
	expiresAt := now + ttlMS

	if _, err := s.db.ExecContext(ctx,
		"INSERT INTO sessions (token_hash, user_id, created_at, expires_at) VALUES (?, ?, ?, ?)",
		HashToken(token), userID, now, expiresAt); err != nil {
		return err
	}

	maxAge := ttlMS / 1000
	expires := time.UnixMilli(now).Add(time.Duration(maxAge) * time.Second).UTC()
	secure := ""
	if s.opts.SecureCookies {
		secure = "; Secure"
	}
	w.Header().Add("Set-Cookie", fmt.Sprintf("%s=%s; Path=/; Expires=%s; Max-Age=%d%s; HttpOnly; SameSite=lax",
		SessionCookie, token, expires.Format(http.TimeFormat), maxAge, secure))
	return nil
}

// ClearSessionCookie writes what `cookies().delete()` sends:
//
//	tabup_session=; Path=/; Expires=Thu, 01 Jan 1970 00:00:00 GMT
func ClearSessionCookie(w http.ResponseWriter) {
	w.Header().Add("Set-Cookie", SessionCookie+"=; Path=/; Expires=Thu, 01 Jan 1970 00:00:00 GMT")
}

// SessionToken is the session cookie's value on the request, or "".
func SessionToken(r *http.Request) string { return CookieValue(r, SessionCookie) }

// CookieValue reads a request cookie the way Next's `cookies().get()` does:
// pairs split on "; ", values percent-decoded, and the last occurrence of a
// name wins (net/http's r.Cookie returns the first).
func CookieValue(r *http.Request, name string) string {
	value := ""
	for _, header := range r.Header.Values("Cookie") {
		for _, pair := range cookieSplit.Split(header, -1) {
			if pair == "" {
				continue
			}
			key, raw, found := strings.Cut(pair, "=")
			if !found {
				if pair == name {
					value = "true"
				}
				continue
			}
			if key != name {
				continue
			}
			if decoded, err := url.PathUnescape(raw); err == nil {
				value = decoded
			}
		}
	}
	return value
}

var cookieSplit = regexp.MustCompile(`; *`)

// CurrentUser is getCurrentUser(): the signed-in account, or nil. An expired
// session is deleted as it is met.
func (s *Service) CurrentUser(r *http.Request) (*User, error) {
	token := SessionToken(r)
	if token == "" {
		return nil, nil
	}
	ctx := r.Context()
	hash := HashToken(token)
	var userID string
	var expiresAt int64
	err := s.db.QueryRowContext(ctx, "SELECT user_id, expires_at FROM sessions WHERE token_hash = ?", hash).
		Scan(&userID, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if expiresAt < s.nowMS() {
		if _, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash = ?", hash); err != nil {
			return nil, err
		}
		return nil, nil
	}
	return s.UserByID(ctx, userID)
}

// DestroySession is destroySession(): the row goes, and the cookie with it.
func (s *Service) DestroySession(w http.ResponseWriter, r *http.Request) error {
	if token := SessionToken(r); token != "" {
		if _, err := s.db.ExecContext(r.Context(), "DELETE FROM sessions WHERE token_hash = ?", HashToken(token)); err != nil {
			return err
		}
	}
	ClearSessionCookie(w)
	return nil
}

// DestroyAllSessions signs an account out everywhere.
func (s *Service) DestroyAllSessions(ctx context.Context, userID string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ?", userID)
	return err
}
