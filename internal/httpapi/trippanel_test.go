package httpapi

import (
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Ulzuhan/tabup/internal/auth"
	"github.com/Ulzuhan/tabup/internal/config"
)

// Use the normal signup, group, permissions, balances and editing handlers.
// Only the external identity provider and the other application's signature
// are supplied by the fixture.
func TestTripPanelReviewAndReceipt(t *testing.T) {
	h := newTripsHarness(t)
	h.signUp("Alex")
	status, group, raw := h.call("POST", "/api/trips", map[string]any{
		"name": "Filipinas", "currency": "EUR", "members": []any{map[string]any{"name": "Sam"}},
	})
	if status != 200 {
		t.Fatal(raw)
	}
	const source, target, issuer, subject = "https://trip.example", "http://127.0.0.1:7135", "https://id.example", "user-one"
	if _, err := h.db.Exec("UPDATE users SET oidc_sub=?", subject); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{TripPanelOrigin: source, TripPanelKey: []byte(strings.Repeat("a", 32)),
		OIDC: &config.OIDC{Issuer: issuer, ClientID: "tabup", RedirectURI: target + "/api/auth/oidc/callback"}}
	s, err := New(Options{Config: cfg, DB: h.db, Auth: auth.New(h.db, auth.Options{}), Deps: Deps{Rates: h.rates, Notifier: h.notes, Invites: NewInvites(h.db)}})
	if err != nil {
		t.Fatal(err)
	}
	members := group["members"].([]any)
	payer := members[0].(map[string]any)["id"].(string)
	other := members[1].(map[string]any)["id"].(string)
	path := "/api/trips/" + group["id"].(string)
	key := strings.Repeat("b", 64)
	body := map[string]any{"op": "quote", "issued": time.Now().Unix(), "key": key, "lang": "en", "kind": "flight", "version": 2,
		"currency": "EUR", "cents": 1001, "day": "2027-02-04", "payer": payer, "people": []string{other, payer}, "group": group["id"]}
	post := func(origin, who string, status int) map[string]any {
		t.Helper()
		payload, _ := json.Marshal(body)
		sig := transferMAC(cfg.TripPanelKey, []string{"trippanel-tabup-v1", source, target, issuer, who, string(payload)})
		envelope, _ := json.Marshal(tripPanelProof{Payload: string(payload), Proof: hex.EncodeToString(sig)})
		req := httptest.NewRequest("POST", target+"/api/trippanel", strings.NewReader(string(envelope)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin)
		req.Header.Set("Cookie", h.cookie)
		out := httptest.NewRecorder()
		s.ServeHTTP(out, req)
		if out.Code != status {
			t.Fatalf("want %d, got %d: %s", status, out.Code, out.Body.String())
		}
		if origin != source && out.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatal("unexpected cross-origin grant")
		}
		var v map[string]any
		if err := json.Unmarshal(out.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	post("https://elsewhere.example", subject, 403)
	post(source, "another-account", 403)
	body["issued"] = time.Now().Unix() - 100
	post(source, subject, 409)
	body["issued"] = time.Now().Unix()
	quote := post(source, subject, 200)["quote"].(map[string]any)
	if quote["before"] != 0.0 || quote["after"] != 500.0 || quote["shares"].(map[string]any)[payer] != 501.0 {
		t.Fatal(quote)
	}
	_, before, _ := h.call("GET", path, nil)
	if len(before["expenses"].([]any)) != 0 {
		t.Fatal("review wrote an expense")
	}
	body["op"] = "confirm"
	body["stamp"] = quote["stamp"]
	body["cents"] = 1200
	post(source, subject, 409)
	body["cents"] = 1001
	receipt := post(source, subject, 200)["receipt"].(map[string]any)
	id := receipt["expense"]
	if id == nil || post(source, subject, 200)["receipt"].(map[string]any)["expense"] != id {
		t.Fatal("confirmation not idempotent")
	}
	_, current, _ := h.call("GET", path, nil)
	expenses := current["expenses"].([]any)
	if len(expenses) != 1 || expenses[0].(map[string]any)["fromTripPanel"] != true {
		t.Fatal("expected a single linked expense")
	}
	if status, _, raw := h.call("PATCH", path+"/expense", map[string]any{"expenseId": id, "amount": 13, "currency": "EUR"}); status != 200 {
		t.Fatal(raw)
	}
	body["op"] = "check"
	body["others"] = []string{key}
	linked := post(source, subject, 200)
	edited := linked["receipt"].(map[string]any)
	if edited["cents"] != 1001.0 || edited["edited"] != true || len(linked["linked"].([]any)) != 1 {
		t.Fatal("original receipt was not preserved")
	}
	if status, _, raw := h.call("DELETE", path+"/expense", map[string]any{"expenseId": id}); status != 200 {
		t.Fatal(raw)
	}
	retired := post(source, subject, 200)
	hidden := retired["receipt"].(map[string]any)
	if hidden["retired"] != true || hidden["group"] != nil || len(retired["linked"].([]any)) != 0 {
		t.Fatal("deletion remained visible")
	}
	body["op"] = "confirm"
	if post(source, subject, 200)["receipt"].(map[string]any)["retired"] != true {
		t.Fatal("recreated a deleted expense")
	}
}
