package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Ulzuhan/tabup/internal/auth"
	"github.com/Ulzuhan/tabup/internal/config"
	"github.com/Ulzuhan/tabup/internal/db"
	"github.com/Ulzuhan/tabup/internal/store"
)

// tripsFakeRates knows one rate (1 EUR = 60 PHP) and records whether the trip lock
// was free while it was asked.
type tripsFakeRates struct {
	db       *sql.DB
	mu       sync.Mutex
	calls    int
	lockFree []bool
	exact    bool
}

func (f *tripsFakeRates) Convert(_ context.Context, amount float64, from, to string, _ int64) (Conversion, error) {
	free := store.Mutex(f.db).TryLock()
	if free {
		store.Mutex(f.db).Unlock()
	}
	f.mu.Lock()
	f.calls++
	f.lockFree = append(f.lockFree, free)
	f.mu.Unlock()
	if from == to {
		return Conversion{Amount: RoundCents(amount), RateUsed: true}, nil
	}
	perEuro := map[string]float64{"EUR": 1, "PHP": 60}
	a, okA := perEuro[from]
	b, okB := perEuro[to]
	if !okA || !okB {
		return Conversion{}, ErrNoRate
	}
	return Conversion{Amount: RoundCents(amount / a * b), RateUsed: f.exact}, nil
}

type tripsNotifier struct {
	mu   sync.Mutex
	sent []Notification
	to   [][]string
}

func (n *tripsNotifier) Notify(ids []string, x Notification) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.sent = append(n.sent, x)
	n.to = append(n.to, ids)
}

type tripsHarness struct {
	t      *testing.T
	ts     *httptest.Server
	db     *sql.DB
	rates  *tripsFakeRates
	notes  *tripsNotifier
	cookie string
}

func newTripsHarness(t *testing.T) *tripsHarness {
	t.Helper()
	sqlDB, err := db.Open(filepath.Join(t.TempDir(), "tabup.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	if err := db.Migrate(context.Background(), sqlDB, nil); err != nil {
		t.Fatal(err)
	}
	rates := &tripsFakeRates{db: sqlDB, exact: true}
	notes := &tripsNotifier{}
	s, err := New(Options{
		Config: config.Config{Registration: config.RegistrationOpen},
		DB:     sqlDB,
		Auth:   auth.New(sqlDB, auth.Options{Registration: config.RegistrationOpen}),
		Deps:   Deps{Rates: rates, Notifier: notes, Invites: NewInvites(sqlDB)},
		Logger: log.New(io.Discard, "", 0),
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	return &tripsHarness{t: t, ts: ts, db: sqlDB, rates: rates, notes: notes}
}

func (h *tripsHarness) call(method, path string, body any) (int, map[string]any, string) {
	h.t.Helper()
	var reader io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = strings.NewReader(string(raw))
	}
	req, err := http.NewRequest(method, h.ts.URL+path, reader)
	if err != nil {
		h.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if h.cookie != "" {
		req.Header.Set("Cookie", h.cookie)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer res.Body.Close()
	if c := res.Header.Get("Set-Cookie"); c != "" {
		h.cookie = strings.SplitN(c, ";", 2)[0]
	}
	raw, _ := io.ReadAll(res.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return res.StatusCode, out, string(raw)
}

func (h *tripsHarness) signUp(name string) {
	h.t.Helper()
	status, _, raw := h.call("POST", "/api/auth/register", map[string]any{
		"email": strings.ToLower(name) + "@example.com", "name": name, "password": "a long enough password",
	})
	if status != 200 {
		h.t.Fatalf("register: %d %s", status, raw)
	}
}

func TestExpensesAndPaymentsAcrossCurrencies(t *testing.T) {
	h := newTripsHarness(t)
	h.signUp("Ana")
	status, trip, raw := h.call("POST", "/api/trips", map[string]any{
		"name": "Manila", "currency": "PHP", "members": []any{map[string]any{"name": "Bea"}},
	})
	if status != 200 {
		t.Fatalf("create: %d %s", status, raw)
	}
	id := trip["id"].(string)
	members := trip["members"].([]any)
	ana := members[0].(map[string]any)["id"].(string)
	bea := members[1].(map[string]any)["id"].(string)

	// In the trip's own currency: no rate, and the lock stays held.
	status, local, _ := h.call("POST", "/api/trips/"+id+"/expense", map[string]any{
		"description": "Jeepney", "amount": 1000, "paidBy": ana,
	})
	if status != 200 || local["amountBase"] != 1000.0 || local["exchangeRate"] != nil {
		t.Fatalf("local expense: %d %v", status, local)
	}
	if h.rates.lockFree[0] {
		t.Error("a same-currency conversion let the lock go")
	}

	// In euros: converted as of its day, with the lock let go meanwhile.
	status, euro, raw := h.call("POST", "/api/trips/"+id+"/expense", map[string]any{
		"description": "Flight", "amount": "50", "currency": "EUR", "paidBy": ana,
	})
	if status != 200 || euro["amount"] != 50.0 || euro["amountBase"] != 3000.0 || euro["currency"] != "EUR" ||
		euro["exchangeRate"] != 50.0/3000.0 || euro["rateAvailable"] != true {
		t.Fatalf("euro expense: %d %s", status, raw)
	}
	if !h.rates.lockFree[1] {
		t.Error("the trip lock was held across a network conversion")
	}
	if len(h.notes.sent) != 2 || h.notes.sent[1].Action != "expense" || h.notes.sent[1].Subject != "Flight" {
		t.Errorf("notifications: %+v", h.notes.sent)
	}

	// Renaming with the whole form re-sent does not touch the money, even if
	// the rate would now be approximate.
	h.rates.exact = false
	calls := h.rates.calls
	status, renamed, _ := h.call("PATCH", "/api/trips/"+id+"/expense", map[string]any{
		"expenseId": euro["id"], "description": "Flight out", "amount": 50, "currency": "EUR", "paidBy": ana,
	})
	if status != 200 || renamed["description"] != "Flight out" || renamed["amountBase"] != 3000.0 ||
		renamed["rateAvailable"] != true || h.rates.calls != calls {
		t.Fatalf("rename: %d %v (rate asked %d times)", status, renamed, h.rates.calls-calls)
	}
	// Changing the amount reconverts.
	status, repriced, _ := h.call("PATCH", "/api/trips/"+id+"/expense", map[string]any{
		"expenseId": euro["id"], "amount": 100, "currency": "EUR",
	})
	if status != 200 || repriced["amountBase"] != 6000.0 || repriced["rateAvailable"] != false {
		t.Fatalf("reprice: %d %v", status, repriced)
	}

	// A settle-up in euros moves the balance by the converted figure.
	status, paid, raw := h.call("POST", "/api/trips/"+id+"/payment", map[string]any{
		"from": bea, "to": ana, "amount": "10,004", "currency": "EUR",
	})
	if status != 200 || paid["amount"] != 10.0 || paid["amountBase"] != 600.0 || paid["currency"] != "EUR" {
		t.Fatalf("payment: %d %s", status, raw)
	}

	// No rate at all: refused, naming both currencies.
	status, _, raw = h.call("POST", "/api/trips/"+id+"/expense", map[string]any{
		"description": "Taxi", "amount": 5, "currency": "USD", "paidBy": ana,
	})
	if status != 502 || !strings.HasSuffix(raw, `"code":"rate_unavailable","from":"USD","to":"PHP"}`) {
		t.Fatalf("no rate: %d %s", status, raw)
	}
	status, _, raw = h.call("POST", "/api/trips/"+id+"/expense", map[string]any{
		"description": "Taxi", "amount": 5, "currency": 7, "paidBy": ana,
	})
	if status != 502 || !strings.HasSuffix(raw, `"from":7,"to":"PHP"}`) {
		t.Fatalf("a currency that is not a string: %d %s", status, raw)
	}

	status, state, raw := h.call("GET", "/api/trips/"+id, nil)
	if status != 200 || state["totalExpenses"] != 7000.0 {
		t.Fatalf("trip: %d %s", status, raw)
	}
	balances := state["balances"].([]any)
	if balances[0].(map[string]any)["balance"] != 2900.0 || balances[1].(map[string]any)["balance"] != -2900.0 {
		t.Errorf("balances: %v", balances)
	}
}

// The top-level keys of GET /api/trips/{id}, in the order Node wrote them.
func TestTripViewKeyOrder(t *testing.T) {
	h := newTripsHarness(t)
	h.signUp("Ana")
	_, trip, _ := h.call("POST", "/api/trips", map[string]any{"name": "Rome", "members": []any{map[string]any{"name": "Bea"}}})
	id := trip["id"].(string)
	ana := trip["members"].([]any)[0].(map[string]any)["id"].(string)
	h.call("POST", "/api/trips/"+id+"/expense", map[string]any{"description": "Pizza", "amount": 10, "paidBy": ana})
	_, _, raw := h.call("GET", "/api/trips/"+id, nil)

	dec := json.NewDecoder(strings.NewReader(raw))
	dec.Token()
	var keys []string
	for dec.More() {
		tok, _ := dec.Token()
		keys = append(keys, tok.(string))
		var skip json.RawMessage
		dec.Decode(&skip)
	}
	want := "id name kind currency budget createdAt version members expenses payments balances settlements " +
		"totalExpenses access you youAccount unclaimed"
	if strings.Join(keys, " ") != want {
		t.Errorf("keys:\n got %s\nwant %s", strings.Join(keys, " "), want)
	}
	if !strings.Contains(raw, `"rateAvailable":true,"mine":true,"comments":0}`) {
		t.Errorf("expense tail: %s", raw)
	}
	if !strings.Contains(raw, `"userId":null}`) || !strings.Contains(raw, `"inTrip":true,"accountEmail":"ana@example.com"}`) {
		t.Errorf("members: %s", raw)
	}
}

func TestCSVExport(t *testing.T) {
	h := newTripsHarness(t)
	h.signUp("Ana")
	_, trip, _ := h.call("POST", "/api/trips", map[string]any{
		"name": "¡Viaje a Begoña!", "members": []any{map[string]any{"name": "Bea"}, map[string]any{"name": "=Cris"}},
	})
	id := trip["id"].(string)
	m := trip["members"].([]any)
	ana := m[0].(map[string]any)["id"].(string)
	bea := m[1].(map[string]any)["id"].(string)
	h.call("PATCH", "/api/trips/"+id, map[string]any{"budget": 50})
	h.call("POST", "/api/trips/"+id+"/expense", map[string]any{
		"description": "Cena", "amount": 10, "paidBy": ana, "date": "2026-03-14", "note": `dijo "ya"`,
	})
	h.call("POST", "/api/trips/"+id+"/payment", map[string]any{"from": bea, "to": ana, "amount": 1, "date": 1773446400000})

	req, _ := http.NewRequest("GET", h.ts.URL+"/api/trips/"+id+"/export", nil)
	req.Header.Set("Cookie", h.cookie)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.Header.Get("Content-Disposition") != `attachment; filename="Viaje_a_Bego_a.csv"` ||
		res.Header.Get("Content-Type") != "text/csv; charset=utf-8" {
		t.Errorf("headers: %v", res.Header)
	}
	want := "\ufeff" + strings.Join([]string{
		`"Trip"`,
		`"Name","¡Viaje a Begoña!"`,
		`"Currency","EUR"`,
		`"Total",10.00`,
		`"Budget",50.00`,
		`"Remaining",40.00`,
		`"People",3`,
		`"Expenses",1`,
		``,
		`"Expenses"`,
		`"Date","Description","Category","Amount","Currency","Amount (EUR)","Paid by","Note","Ana","Bea","'=Cris"`,
		`"2026-03-14","Cena","other",10.00,"EUR",10.00,"Ana","dijo ""ya""",3.34,3.33,3.33`,
		``,
		`"Payments"`,
		`"Date","From","To","Amount","Currency","Amount (EUR)","Note"`,
		`"2026-03-14","Bea","Ana",1.00,"EUR",1.00,""`,
		``,
		`"Balances"`,
		`"Person","Paid","Owes","Balance"`,
		`"Ana",9.00,3.34,5.66`,
		`"Bea",0.00,2.33,-2.33`,
		`"'=Cris",0.00,3.33,-3.33`,
		``,
		`"Who pays whom"`,
		`"From","To","Amount"`,
		`"'=Cris","Ana",3.33`,
		`"Bea","Ana",2.33`,
	}, "\r\n")
	if string(body) != want {
		t.Errorf("CSV:\n%s\nwant:\n%s", body, want)
	}
}
