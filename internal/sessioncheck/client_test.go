package sessioncheck

import (
	"context"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

const cli = "11111111-1111-4111-a111-111111111111"
const usr = "22222222-2222-4222-a222-222222222222"
const sid = "33333333-3333-4333-a333-333333333333"

func TestSessionBinding(t *testing.T) {
	token := "header." + base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"`+usr+`","client_id":"`+cli+`","session_id":"`+sid+`"}`)) + ".signature"
	if SessionID(token, usr, cli) != sid {
		t.Fatal("missing selector")
	}
	if SessionID(token, cli, cli) != "" || SessionID(token, usr, usr) != "" || SessionID(token+".more", usr, cli) != "" || SessionID("opaque", usr, cli) != "" {
		t.Fatal("bad selector")
	}
	var disabled *Client
	if ok, err := disabled.NewSession(t.Context(), "local", ""); !ok || err != nil {
		t.Fatal("standalone mode")
	}
}

func TestSessionConfig(t *testing.T) {
	t.Setenv("LAB_OIDC_CLIENT_ID", cli)
	t.Setenv("LAB_OIDC_ISSUER", "https://id.example.invalid/auth/v1")
	for _, v := range []string{"", "relative/check.sock", "https://example.invalid/check.sock", "/tmp/../check.sock", "/run/wrong.sock"} {
		t.Setenv("LAB_ACCOUNT_SESSION_SOCKET", v)
		if c, err := FromEnv("LAB"); err == nil || c != nil {
			t.Fatal("invalid socket")
		}
	}
	t.Setenv("LAB_ACCOUNT_SESSION_SOCKET", "/run/absent/check.sock")
	c, e := FromEnv("LAB")
	if e != nil {
		t.Fatal(e)
	}
	if ok, e := c.NewSession(t.Context(), usr, ""); ok || e != ErrUnavailable {
		t.Fatal("new session without id")
	}
	if ok, e := c.NewSession(t.Context(), usr, sid); ok || e != ErrUnavailable {
		t.Fatal("missing check service")
	}
	if ok, e := c.Check(t.Context(), usr, ""); ok || e != nil {
		t.Fatal("session without a provider id")
	}
	t.Setenv("LAB_OIDC_CLIENT_ID", "")
	if c, err := FromEnv("LAB"); err == nil || c != nil {
		t.Fatal("missing client binding")
	}
}

func TestSessionRevalidation(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "verify-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "check.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LAB_ACCOUNT_SESSION_SOCKET", socket)
	t.Setenv("LAB_OIDC_CLIENT_ID", cli)
	t.Setenv("LAB_OIDC_ISSUER", "https://id.example.invalid/auth/v1")
	c, e := FromEnv("LAB")
	if e != nil {
		t.Fatal(e)
	}
	var calls atomic.Int32
	srv := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		expected := `{"client":"` + cli + `","subject":"` + usr + `","session":"` + sid + `"}`
		if err != nil || r.Method != "POST" || r.RequestURI != "/v1/check" || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || string(b) != expected {
			t.Error("unexpected request")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		switch calls.Add(1) {
		case 1, 7:
			io.WriteString(w, `{"active":true}`)
		case 2:
			io.WriteString(w, `{"active":false}`)
		case 3:
			w.WriteHeader(503)
		case 4:
			io.WriteString(w, `{"active":true}{}`)
		case 5:
			w.Header().Set("Location", "http://account.local/v1/check")
			w.WriteHeader(307)
		case 6:
			w.Header().Del("Cache-Control")
			io.WriteString(w, `{"active":true}`)
		case 8:
			<-r.Context().Done()
		}
	})}
	go srv.Serve(ln)
	defer srv.Close()
	defer c.http.CloseIdleConnections()
	for i := 1; i <= 7; i++ {
		ok, e := c.NewSession(t.Context(), usr, sid)
		if (i == 1 || i == 7) != ok || ((i >= 3 && i <= 6) != (e == ErrUnavailable)) || int(calls.Load()) != i {
			t.Fatalf("unexpected result %d", i)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if ok, e := c.Check(ctx, usr, sid); ok || e != ErrUnavailable {
		t.Fatal("cancelled call")
	}
}
