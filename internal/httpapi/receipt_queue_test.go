package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

type onReceiptRead struct {
	io.Reader
	once  sync.Once
	begin func()
}

func (r *onReceiptRead) Read(p []byte) (int, error) {
	r.once.Do(r.begin)
	return r.Reader.Read(p)
}

// Exercise the real authentication chain. The first read comes after the
// initial access check, so this is deterministic even on very fast machines.
func TestReceiptSessionEndsDuringUpload(t *testing.T) {
	env := newIntegEnv(t, Deps{})
	ana := env.register(t, "Ana")
	trip := env.trip(t, ana)
	body, ct := integMultipart(t, "photo", "ticket.jpg", integPhotoJPEG(t))
	loggedOut := false
	reader := &onReceiptRead{Reader: body, begin: func() {
		if r := ana.jsonCall(t, "POST", "/api/auth/logout", "{}"); r.status != 200 {
			t.Fatalf("logout: %d", r.status)
		}
		loggedOut = true
	}}
	r := httptest.NewRequest("POST", "/api/trips/"+trip+"/receipt", reader)
	r.Header.Set("Cookie", ana.cookie)
	r.Header.Set("Content-Type", ct)
	r.Header.Set("X-TabUp-Account", ana.userID)
	w := httptest.NewRecorder()
	env.srv.ServeHTTP(w, r)
	if !loggedOut || w.Code != http.StatusUnauthorized || env.ollama.calls != 0 {
		t.Fatalf("logout=%v upload=%d OCR=%d", loggedOut, w.Code, env.ollama.calls)
	}
	if _, err := os.Stat(filepath.Join(env.dataDir, "receipts", trip)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected directory after logout: %v", err)
	}
}

func TestCancelledReceiptDoesNotBufferBodyOrLeakSlot(t *testing.T) {
	env := newIntegEnv(t, Deps{})
	ana := env.register(t, "Ana")
	trip := env.trip(t, ana)
	slots := env.srv.integrations.uploadSlots
	if cap(slots) == 0 {
		t.Fatal("no upload slots")
	}
	for range cap(slots) {
		slots <- struct{}{}
	}
	photo := integPhotoJPEG(t)
	body, ct := integMultipart(t, "photo", "ticket.jpg", photo)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := httptest.NewRequestWithContext(ctx, "POST", "/api/trips/"+trip+"/receipt",
		&onReceiptRead{Reader: body, begin: func() { t.Fatal("read while all slots were occupied") }})
	r.Header.Set("Content-Type", ct)
	if env.srv.storeReceipt(httptest.NewRecorder(), r, trip, ana.userID) != nil || len(slots) != cap(slots) {
		t.Fatal("a cancelled waiter changed slot ownership")
	}
	for range cap(slots) {
		<-slots
	}
	for _, tc := range []struct {
		body   []byte
		status int
	}{{photo[:4], 400}, {photo, 200}} {
		got := ana.upload(t, trip, "?scan=false", tc.body, "ticket.jpg", map[string]string{"X-TabUp-Account": ana.userID})
		if got.status != tc.status || len(slots) != 0 {
			t.Fatalf("got %d, want %d, slots=%d", got.status, tc.status, len(slots))
		}
	}
}
