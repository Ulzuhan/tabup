package httpapi

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ulzuhan/tabup/internal/auth"
	"github.com/Ulzuhan/tabup/internal/sessioncheck"
)

// Account may take a while. During that call the trips write lock must
// remain available to everyone, and local logout must still take effect.
func TestAccountBeforeTripLock(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "tripcheck-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "check.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	t.Setenv("TEST_ACCOUNT_SESSION_SOCKET", path)
	t.Setenv("TEST_OIDC_CLIENT_ID", "11111111-1111-4111-a111-111111111111")
	t.Setenv("TEST_OIDC_ISSUER", "https://id.example.invalid/auth/v1")
	checker, err := sessioncheck.FromEnv("TEST")
	if err != nil {
		t.Fatal(err)
	}
	h := newTripsHarness(t)
	s := h.ts.Config.Handler.(*Server)
	a := auth.New(h.db, auth.Options{SessionCheck: checker})
	s.auth = a
	ctx := t.Context()
	user, err := a.LinkOrCreateFromIdentity(ctx, auth.Identity{Sub: "22222222-2222-4222-a222-222222222222", Email: "test@example.invalid", EmailVerified: true})
	if err != nil {
		t.Fatal(err)
	}
	fresh := func() *http.Request {
		t.Helper()
		cookie := httptest.NewRecorder()
		if err := a.CreateOIDCSession(ctx, cookie, user.ID, "33333333-3333-4333-a333-333333333333"); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("GET", "/api/trips", nil)
		req.AddCookie(cookie.Result().Cookies()[0])
		return req
	}
	var calls atomic.Int32
	const delayAtCall = 2
	waiting, release := make(chan struct{}), make(chan struct{})
	stub := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		if calls.Add(1) == delayAtCall {
			close(waiting)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"active":true}`)
	})}
	go stub.Serve(ln)
	defer stub.Close()
	req := fresh()
	call := func(r *http.Request) int {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Code
	}
	if code := call(req); code != 200 || calls.Load() != 1 {
		t.Fatalf("one check expected, status %d calls %d", code, calls.Load())
	}
	second := req.Clone(ctx)
	done := make(chan int, 1)
	go func() { done <- call(second) }()
	select {
	case <-waiting:
	case <-time.After(4 * time.Second):
		t.Fatal("no fresh check")
	}
	free := s.trips.mu.TryLock()
	if free {
		s.trips.mu.Unlock()
	}
	err = a.DestroySession(httptest.NewRecorder(), req)
	close(release)
	if code := <-done; err != nil || code != 401 || !free || calls.Load() != 2 {
		t.Fatalf("local logout during check: err %v, status %d, lock free %t, calls %d", err, code, free, calls.Load())
	}
}
