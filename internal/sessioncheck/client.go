// Package sessioncheck asks the local Account service whether a previously
// authenticated browser session is still active. No bearer token, refresh
// token, email address or browser cookie crosses this boundary.
package sessioncheck

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var ErrUnavailable = errors.New("account session check unavailable")
var uuid = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

type Client struct {
	id   string
	http *http.Client
}

// An absent setting preserves standalone installs. Once configured a missing
// socket is a temporary failure, never a reason to trust the cookie alone.
func FromEnv(prefix string) (*Client, error) {
	socket, ok := os.LookupEnv(prefix + "_ACCOUNT_SESSION_SOCKET")
	if !ok {
		return nil, nil
	}
	id := strings.TrimSpace(os.Getenv(prefix + "_OIDC_CLIENT_ID"))
	if !uuid.MatchString(id) || strings.TrimSpace(os.Getenv(prefix+"_OIDC_ISSUER")) == "" || !filepath.IsAbs(socket) || filepath.Clean(socket) != socket || filepath.Base(socket) != "check.sock" || len(socket) > 100 {
		return nil, errors.New("invalid Account session socket or OIDC configuration")
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 350 * time.Millisecond}).DialContext(ctx, "unix", socket)
	}, MaxConnsPerHost: 8, MaxIdleConnsPerHost: 4, IdleConnTimeout: 15 * time.Second, MaxResponseHeaderBytes: 4096, DisableCompression: true}
	return &Client{id: id, http: &http.Client{Transport: transport, Timeout: 1250 * time.Millisecond, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

// SessionID takes only a selector from the provider's token after UserInfo
// has authenticated the subject. The selector cannot grant access. Account
// must independently match it against the subject, group and OAuth client.
func SessionID(token, sub, client string) string {
	if len(token) > 32768 {
		return ""
	}
	parts := strings.SplitN(token, ".", 4)
	if len(parts) != 3 || parts[0] == "" || parts[2] == "" {
		return ""
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	var claims struct {
		Sub    string `json:"sub"`
		Client string `json:"client_id"`
		SID    string `json:"session_id"`
	}
	if err != nil || json.Unmarshal(b, &claims) != nil || claims.Sub != sub || claims.Client != client || !uuid.MatchString(claims.SID) {
		return ""
	}
	return claims.SID
}

// NewSession never falls back to a legacy session without an exact identifier.
func (c *Client) NewSession(ctx context.Context, sub, sid string) (bool, error) {
	if c == nil {
		return true, nil
	}
	if !uuid.MatchString(sid) {
		return false, ErrUnavailable
	}
	return c.Check(ctx, sub, sid)
}

// Check requires an exact binding. Never substitute a different active
// session of the same account, even for a cookie issued before migration.
func (c *Client) Check(ctx context.Context, sub, sid string) (bool, error) {
	if c == nil {
		return true, nil
	}
	if !uuid.MatchString(sub) || !uuid.MatchString(sid) {
		return false, nil
	}
	body, err := json.Marshal(struct {
		Client  string `json:"client"`
		Subject string `json:"subject"`
		Session string `json:"session"`
	}{c.id, sub, sid})
	if err != nil {
		return false, ErrUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://account.local/v1/check", bytes.NewReader(body))
	if err != nil {
		return false, ErrUnavailable
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return false, ErrUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "application/json" || res.Header.Get("Cache-Control") != "no-store" {
		return false, ErrUnavailable
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 32))
	if err != nil {
		return false, ErrUnavailable
	}
	switch string(b) {
	case `{"active":true}`:
		return true, nil
	case `{"active":false}`:
		return false, nil
	default:
		return false, ErrUnavailable
	}
}
