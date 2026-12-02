package auth

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ulzuhan/tabup/internal/db"
)

// Hashes made by Node's crypto.scryptSync with the same salt, so a password
// set by either server verifies on the other.
const (
	nodeHash    = "scrypt$32768$8$3$00112233445566778899aabbccddeeff$f0dc9637d906c34d02605b87f9c7cb2b8bae711b0469fcd9deacd7c48e99fd86f5ed9cd745cae508a7aeccbbdaff0592b98f62c2c84f2f8bd142aef21332e847"
	nodeOldHash = "scrypt$16384$8$1$00112233445566778899aabbccddeeff$439f06436d83e008c05484e53429d6973f6892a2f46b150a4734c183e6d732c95f303b694bd55da8df9576b12709da4e847e6188d16bc843250a047a83cb4af8"
)

func newService(t *testing.T) *Service {
	t.Helper()
	sqlDB, err := db.Open(filepath.Join(t.TempDir(), "tabup.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	if err := db.Migrate(context.Background(), sqlDB, nil); err != nil {
		t.Fatal(err)
	}
	return New(sqlDB, Options{})
}

func TestPasswordsInterchangeableWithNode(t *testing.T) {
	s := newService(t)
	ctx := context.Background()
	if !s.VerifyPassword(ctx, "correct horse battery", nodeHash) {
		t.Fatal("a Node hash does not verify")
	}
	if s.VerifyPassword(ctx, "wrong", nodeHash) {
		t.Fatal("a wrong password verifies")
	}
	if !s.VerifyPassword(ctx, "old password", nodeOldHash) {
		t.Fatal("older cost parameters must still verify")
	}
	for _, bad := range []string{"", "oidc$abcdef", "scrypt$x$8$3$00$00", "scrypt$32768$8$3$zz$00", "scrypt$32768$8$3$00$"} {
		if s.VerifyPassword(ctx, "x", bad) {
			t.Errorf("%q verified", bad)
		}
	}
	h, err := s.HashPassword(ctx, "a new password")
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(h, "$")
	if len(parts) != 6 || !strings.HasPrefix(h, "scrypt$32768$8$3$") || len(parts[4]) != 32 || len(parts[5]) != 128 {
		t.Fatalf("hash format: %s", h)
	}
	if !s.VerifyPassword(ctx, "a new password", h) {
		t.Fatal("own hash does not verify")
	}
}

func TestLoginRehashesOldCost(t *testing.T) {
	s := newService(t)
	ctx := context.Background()
	if _, err := s.db.Exec(`INSERT INTO users (id, email, name, password_hash, created_at, role, approved_at)
		VALUES ('u1', 'a@example.com', 'A', ?, 1, 'admin', 1)`, nodeOldHash); err != nil {
		t.Fatal(err)
	}
	u, err := s.Authenticate(ctx, " A@Example.com ", "old password")
	if err != nil || u == nil {
		t.Fatalf("authenticate: %v %v", u, err)
	}
	var stored string
	if err := s.db.QueryRow("SELECT password_hash FROM users WHERE id = 'u1'").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(stored, currentPrefix) {
		t.Fatalf("not rehashed: %s", stored)
	}
}

func TestHashToken(t *testing.T) {
	// sha256 hex of the token string, as createHash("sha256").update(token).
	if got := HashToken("abc-token_XYZ"); got != "522b31653472612f717c3a018a3ea745c3423b4132fa5393606ab307991a3ae5" {
		t.Fatal(got)
	}
	if n := len(NewToken()); n != 43 {
		t.Fatalf("token length %d, want 43 (32 bytes base64url)", n)
	}
}

func TestSessionLifecycle(t *testing.T) {
	s := newService(t)
	ctx := context.Background()
	u, err := s.CreateUser(ctx, "Ana@Example.com", " Ana ", "password123", false)
	if err != nil || u == nil {
		t.Fatal(err)
	}
	if u.Role != "admin" || u.ApprovedAt == nil || u.Email != "ana@example.com" || u.Name != "Ana" {
		t.Fatalf("first account: %+v", u)
	}
	if dup, err := s.CreateUser(ctx, "ana@example.com", "Again", "password123", true); err != nil || dup != nil {
		t.Fatalf("duplicate: %v %v", dup, err)
	}

	rec := httptest.NewRecorder()
	if err := s.CreateSession(ctx, rec, u.ID); err != nil {
		t.Fatal(err)
	}
	cookie := rec.Header().Get("Set-Cookie")
	if !strings.HasSuffix(cookie, "; Max-Age=43200; HttpOnly; SameSite=lax") || !strings.HasPrefix(cookie, "tabup_session=") {
		t.Fatalf("cookie: %s", cookie)
	}
	token := strings.TrimPrefix(strings.SplitN(cookie, ";", 2)[0], "tabup_session=")

	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Cookie", "other=1; tabup_session=stale; tabup_session="+token)
	got, err := s.CurrentUser(req)
	if err != nil || got == nil || got.ID != u.ID {
		t.Fatalf("current user (last cookie wins): %v %v", got, err)
	}

	// Expired sessions are deleted as they are met.
	s.SetClock(func() time.Time { return time.Now().Add(13 * time.Hour) })
	if got, _ := s.CurrentUser(req); got != nil {
		t.Fatal("expired session still valid")
	}
	var n int
	_ = s.db.QueryRow("SELECT COUNT(*) FROM sessions").Scan(&n)
	if n != 0 {
		t.Fatalf("expired session not deleted: %d", n)
	}
}

func TestIsValidEmail(t *testing.T) {
	cases := map[string]bool{
		"a@b.cc":                           true,
		"a@b.c":                            false,
		"a@.cc":                            false,
		"@b.cc":                            false,
		"a b@c.dd":                         false,
		"a@b@c.dd":                         false,
		"a@b.c.d":                          true, // [^\s@]{2,} takes "c.d"
		"a@b.co.d":                         true,
		"not-an-email":                     false,
		"a@b.🦊":                            true, // two UTF-16 units after the dot
		"a@b.c ":                           false,
		strings.Repeat("a", 250) + "@b.cc": false,
	}
	for in, want := range cases {
		if got := IsValidEmail(in); got != want {
			t.Errorf("IsValidEmail(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestClientAddress(t *testing.T) {
	cases := []struct {
		headers map[string]string
		remote  string
		want    string
	}{
		{nil, "127.0.0.1:5000", ""},
		{nil, "[::1]:5000", ""},
		{nil, "203.0.113.5:5000", "203.0.113.5"},
		{map[string]string{"X-Forwarded-For": "198.51.100.1, 10.0.0.1"}, "127.0.0.1:1", "198.51.100.1"},
		{map[string]string{"X-Forwarded-For": ""}, "203.0.113.5:5000", ""},
		{map[string]string{"X-Forwarded-For": "::ffff:127.0.0.1"}, "203.0.113.5:5000", ""},
		{map[string]string{"X-Real-IP": "192.0.2.1", "X-Forwarded-For": "198.51.100.1"}, "", "192.0.2.1"},
		{map[string]string{"CF-Connecting-IP": " 192.0.2.9 ", "X-Real-IP": "192.0.2.1"}, "", "192.0.2.9"},
	}
	for i, c := range cases {
		r := httptest.NewRequest("POST", "/", nil)
		r.RemoteAddr = c.remote
		for k, v := range c.headers {
			r.Header.Set(k, v)
		}
		if got := ClientAddress(r); got != c.want {
			t.Errorf("case %d: %q, want %q", i, got, c.want)
		}
	}
}

func TestThrottle(t *testing.T) {
	s := newService(t)
	now := time.Now()
	s.SetClock(func() time.Time { return now })
	for range 10 {
		if s.TooManyAttempts("k") {
			t.Fatal("throttled too early")
		}
		s.RecordAttempt("k")
	}
	if !s.TooManyAttempts("k") {
		t.Fatal("not throttled after 10")
	}
	now = now.Add(15*time.Minute + time.Millisecond)
	if s.TooManyAttempts("k") {
		t.Fatal("still throttled after the window")
	}
}
