// Package push is src/lib/push.ts: Web Push sent by this server and nobody
// else.
//
// A browser hands out a URL on its vendor's push service and this server
// POSTs an encrypted payload to it (RFC 8291, aes128gcm), signed with a key
// pair it generated itself (VAPID, RFC 8292). The pair lives in app_settings
// under the same keys and in the same encoding web-push used, so browsers
// subscribed while Node was serving keep receiving.
//
// Nothing here may break a write: Notify returns at once and never fails the
// caller.
package push

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Ulzuhan/tabup/internal/db"
)

const (
	settingPublic  = "vapid_public_key"
	settingPrivate = "vapid_private_key"
	// ttl is the TTL header Node sent: a day.
	ttl = 60 * 60 * 24
	// sendTimeout bounds one delivery; web-push had none, but a push service
	// that never answers must not hold a goroutine forever.
	sendTimeout = 30 * time.Second
)

// Notification is the payload: the pieces of a sentence the service worker
// assembles in the reader's language. Field order is the JSON order.
type Notification struct {
	Action  string `json:"action"`
	Trip    string `json:"trip"`
	Actor   string `json:"actor"`
	Subject string `json:"subject"`
	URL     string `json:"url"`
}

// Options configures a Service.
type Options struct {
	// Subject is TABUP_PUSH_SUBJECT (default mailto:tabup@localhost).
	Subject string
	// Logger receives delivery failures, as console.error did.
	Logger *log.Logger
	// Client sends the notifications. The default does not follow redirects
	// (web-push did not) and refuses to connect to loopback, private and
	// link-local addresses, which closes the gap pushEndpointProblem left
	// open: a public name that resolves to an address inside the network.
	Client *http.Client
	// Now defaults to time.Now.
	Now func() time.Time
}

// Service stores subscriptions and sends notifications.
type Service struct {
	db      *sql.DB
	subject string
	logger  *log.Logger
	client  *http.Client
	now     func() time.Time

	// Deliveries in flight, so shutdown can wait for them (or cut them)
	// before the database closes.
	wg     sync.WaitGroup
	ctx    context.Context
	cancel context.CancelFunc
}

// New returns a Service on sqlDB.
func New(sqlDB *sql.DB, o Options) *Service {
	if o.Subject == "" {
		o.Subject = "mailto:tabup@localhost"
	}
	if o.Logger == nil {
		o.Logger = log.Default()
	}
	if o.Client == nil {
		o.Client = DefaultClient()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{db: sqlDB, subject: o.Subject, logger: o.Logger, client: o.Client, now: o.Now, ctx: ctx, cancel: cancel}
}

// DefaultClient is the client deliveries use: direct (no proxy, as Node's
// https.request), no redirects, and no connections to non-public addresses.
func DefaultClient() *http.Client {
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip := net.ParseIP(host)
			if ip == nil || !ip.IsGlobalUnicast() || ip.IsPrivate() {
				return fmt.Errorf("push: refusing to connect to %s", host)
			}
			return nil
		},
	}
	return &http.Client{
		Transport: &http.Transport{
			Proxy:               nil,
			DialContext:         dialer.DialContext,
			TLSHandshakeTimeout: 10 * time.Second,
			MaxIdleConns:        10,
			IdleConnTimeout:     90 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       sendTimeout,
	}
}

// ─── Keys ───────────────────────────────────────────────────────────

// keys is keys(): the instance's pair, generated on first use and kept.
// Read back after inserting: two requests racing on first use each generate
// a pair, and only one of them wins.
func (s *Service) keys(ctx context.Context) (publicB64, privateB64 string, err error) {
	for attempt := 0; attempt < 2; attempt++ {
		rows, err := s.db.QueryContext(ctx,
			`SELECT key, value FROM app_settings WHERE key IN (?, ?)`, settingPublic, settingPrivate)
		if err != nil {
			return "", "", err
		}
		found := map[string]string{}
		for rows.Next() {
			var k, v string
			if err := rows.Scan(&k, &v); err != nil {
				rows.Close()
				return "", "", err
			}
			found[k] = v
		}
		if err := rows.Close(); err != nil {
			return "", "", err
		}
		if found[settingPublic] != "" && found[settingPrivate] != "" {
			return found[settingPublic], found[settingPrivate], nil
		}
		pub, priv, err := GenerateVAPIDKeys()
		if err != nil {
			return "", "", err
		}
		if _, err := s.db.ExecContext(ctx,
			`INSERT INTO app_settings (key, value) VALUES (?, ?), (?, ?) ON CONFLICT DO NOTHING`,
			settingPublic, pub, settingPrivate, priv); err != nil {
			return "", "", err
		}
	}
	return "", "", errors.New("push: the VAPID keys could not be stored")
}

// GenerateVAPIDKeys is webpush.generateVAPIDKeys(): a P-256 pair as
// base64url, the public half uncompressed (65 bytes), the private 32 bytes.
func GenerateVAPIDKeys() (publicB64, privateB64 string, err error) {
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	return encodeB64URL(key.PublicKey().Bytes()), encodeB64URL(key.Bytes()), nil
}

// PublicKey is publicKey(): the half a browser needs to subscribe.
func (s *Service) PublicKey(ctx context.Context) (string, error) {
	pub, _, err := s.keys(ctx)
	return pub, err
}

// ─── Subscriptions ──────────────────────────────────────────────────

// Save is saveSubscription(): the same browser re-subscribed by another
// account on it now belongs to whoever is signed in.
func (s *Service) Save(ctx context.Context, userID, endpoint, p256dh, auth string) error {
	now := db.NowMS()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO push_subscriptions (endpoint, user_id, p256dh, auth, created_at) VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT (endpoint) DO UPDATE SET user_id = ?, p256dh = ?, auth = ?, created_at = ?`,
		endpoint, userID, p256dh, auth, now, userID, p256dh, auth, now)
	return err
}

// Remove is removeSubscription(endpoint, userId): scoped to the account
// when userID is not "" (a request naming an endpoint is a claim, not proof
// of owning it); unscoped when the push service said the browser is gone.
func (s *Service) Remove(ctx context.Context, endpoint, userID string) error {
	var err error
	if userID != "" {
		_, err = s.db.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE endpoint = ? AND user_id = ?`, endpoint, userID)
	} else {
		_, err = s.db.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE endpoint = ?`, endpoint)
	}
	return err
}

// IsSubscribed is isSubscribed(userId, endpoint).
func (s *Service) IsSubscribed(ctx context.Context, userID, endpoint string) (bool, error) {
	var found string
	err := s.db.QueryRowContext(ctx,
		`SELECT endpoint FROM push_subscriptions WHERE endpoint = ? AND user_id = ?`, endpoint, userID).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// ─── Sending ────────────────────────────────────────────────────────

// preference is PREFERENCIA: which column of users switches each class off.
// `joined` has none and cannot be switched off.
var preference = map[string]string{
	"expense": "notify_expenses",
	"payment": "notify_settlements",
	"comment": "notify_comments",
}

type subscription struct{ endpoint, p256dh, auth string }

// Notify is notify(userIds, notification): every browser of every listed
// account that has this class of notification on. It returns at once; the
// queries run in the background too, so a caller still inside a transaction
// (the database has a single connection) cannot deadlock on them.
func (s *Service) Notify(userIDs []string, n Notification) {
	if len(userIDs) == 0 {
		return
	}
	ids := append([]string(nil), userIDs...)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		if err := s.notify(s.ctx, ids, n); err != nil {
			s.logger.Printf("Push failed: %v", err)
		}
	}()
}

func (s *Service) notify(ctx context.Context, userIDs []string, n Notification) error {
	if column, ok := preference[n.Action]; ok {
		wanted, err := s.queryStrings(ctx,
			`SELECT id FROM users WHERE id IN (`+placeholders(len(userIDs))+`) AND `+column+` = 1`, userIDs)
		if err != nil {
			return err
		}
		if len(wanted) == 0 {
			return nil
		}
		userIDs = wanted
	}

	rows, err := s.db.QueryContext(ctx,
		`SELECT endpoint, p256dh, auth FROM push_subscriptions WHERE user_id IN (`+placeholders(len(userIDs))+`)`,
		anys(userIDs)...)
	if err != nil {
		return err
	}
	var subs []subscription
	for rows.Next() {
		var sub subscription
		if err := rows.Scan(&sub.endpoint, &sub.p256dh, &sub.auth); err != nil {
			rows.Close()
			return err
		}
		subs = append(subs, sub)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if len(subs) == 0 {
		return nil
	}

	pub, priv, err := s.keys(ctx)
	if err != nil {
		return err
	}
	key, err := parseVAPID(pub, priv)
	if err != nil {
		return err
	}
	var payload bytes.Buffer
	enc := json.NewEncoder(&payload)
	enc.SetEscapeHTML(false) // JSON.stringify does not escape <, > and &
	if err := enc.Encode(n); err != nil {
		return err
	}
	body := bytes.TrimSuffix(payload.Bytes(), []byte("\n"))

	for _, sub := range subs {
		s.wg.Add(1)
		go func(sub subscription) {
			defer s.wg.Done()
			status, err := s.send(ctx, key, sub, body)
			switch {
			case status == http.StatusNotFound || status == http.StatusGone:
				// The push service saying that browser is gone for good.
				if err := s.Remove(context.WithoutCancel(ctx), sub.endpoint, ""); err != nil {
					s.logger.Printf("Push failed: %v", err)
				}
			case err != nil && status != 0:
				s.logger.Printf("Push failed: %d", status)
			case err != nil:
				s.logger.Printf("Push failed: %v", err)
			}
		}(sub)
	}
	return nil
}

// send delivers one encrypted payload. status is the push service's answer
// (0 when there was none); err is non-nil for anything but a 2xx.
func (s *Service) send(ctx context.Context, key *vapidKey, sub subscription, payload []byte) (int, error) {
	uaPublic, err := decodeB64URL(sub.p256dh)
	if err != nil {
		return 0, fmt.Errorf("the subscription p256dh value is not base64url: %w", err)
	}
	authSecret, err := decodeB64URL(sub.auth)
	if err != nil {
		return 0, fmt.Errorf("the subscription auth key is not base64url: %w", err)
	}
	ephemeral, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return 0, err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return 0, err
	}
	body, err := encrypt(payload, uaPublic, authSecret, ephemeral, salt)
	if err != nil {
		return 0, err
	}
	authorization, err := key.authorization(sub.endpoint, s.subject, s.now())
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	h := req.Header
	h.Set("TTL", strconv.Itoa(ttl))
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Encoding", "aes128gcm")
	h.Set("Authorization", authorization)
	h.Set("Urgency", "normal")
	res, err := s.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return res.StatusCode, errors.New("Received unexpected response code")
	}
	return res.StatusCode, nil
}

// Drain waits for deliveries in flight, cancelling them after timeout. Called
// on shutdown before the database closes.
func (s *Service) Drain(timeout time.Duration) {
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
		return
	case <-time.After(timeout):
	}
	s.cancel()
	<-done
}

func (s *Service) queryStrings(ctx context.Context, query string, args []string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, query, anys(args)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func placeholders(n int) string { return strings.TrimSuffix(strings.Repeat("?, ", n), ", ") }

func anys(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}
