package httpapi

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
)

type moneyNotices struct{ count atomic.Int32 }

func (n *moneyNotices) Notify(_ []string, _ Notification) { n.count.Add(1) }

func TestEntryReceiptBeforeConversion(t *testing.T) {
	rate := &integFixedRates{usd: 1.25}
	notices := new(moneyNotices)
	env := newIntegEnv(t, Deps{Rates: rate, Notifier: notices})
	owner := env.register(t, "Mina")
	group := owner.jsonCall(t, "POST", "/api/trips", `{"name":"Beach","currency":"EUR","members":[{"name":"Sam"},{"name":"Jo"}]}`)
	var trip tripCreated
	if group.status != 200 || json.Unmarshal([]byte(group.body), &trip) != nil || len(trip.Members) != 3 {
		t.Fatal(group.status, group.body)
	}
	path := "/api/trips/" + trip.ID
	a, b := trip.Members[0].ID, trip.Members[1].ID
	spend := fmt.Sprintf(`{"description":"Breakfast","amount":"12,50","paidBy":%q,"currency":"USD","clientId":"spend-1","expectedBase":10}`, a)
	pay := fmt.Sprintf(`{"amount":"1,25","from":%q,"to":%q,"currency":"USD","clientId":"pay-1","expectedBase":1}`, b, a)
	if r := owner.call(t, "POST", path+"/expense", strings.NewReader(spend), map[string]string{"X-TabUp-Account": "stale"}); r.status != 401 {
		t.Fatalf("wrong owner: %d", r.status)
	}
	for _, r := range []struct{ kind, body string }{{"expense", spend}, {"payment", pay}} {
		rate.usd = 1.50
		if mismatch := owner.jsonCall(t, "POST", path+"/"+r.kind, r.body); mismatch.status != 409 || mismatch.json(t)["code"] != "entry_changed" {
			t.Fatalf("preview mismatch: %+v", mismatch)
		}
		rate.usd = 1.25
		first := owner.jsonCall(t, "POST", path+"/"+r.kind, r.body)
		if first.status != 200 {
			t.Fatal(first.body)
		}
		before := owner.jsonCall(t, "GET", path, "")
		rate.usd = 2
		second := owner.jsonCall(t, "POST", path+"/"+r.kind, r.body)
		if second.status != 200 || second.json(t)["id"] != first.json(t)["id"] || second.json(t)["amountBase"] != first.json(t)["amountBase"] {
			t.Fatalf("lost response: %s %s", first.body, second.body)
		}
		if after := owner.jsonCall(t, "GET", path, ""); after.body != before.body {
			t.Fatal("replay changed trip")
		}
	}
	var count int
	err := env.db.QueryRow(`SELECT COUNT(*) FROM activity WHERE trip_id=? AND action IN ('expenseAdded','paymentAdded')`, trip.ID).Scan(&count)
	if err != nil || count != 2 || notices.count.Load() != 2 {
		t.Fatalf("events %d, pushes %d: %v", count, notices.count.Load(), err)
	}
	view := owner.jsonCall(t, "GET", path, "")
	for _, want := range []string{`"clientId":"spend-1"`, `"clientId":"pay-1"`, `"totalPaid":10`, `"totalExpenses":10`} {
		if !strings.Contains(view.body, want) {
			t.Errorf("missing %s", want)
		}
	}
	firstExpense := view.json(t)["expenses"].([]any)[0].(map[string]any)
	edit := func(fields string) map[string]any {
		body := fmt.Sprintf(`{"expenseId":%q,%s}`, firstExpense["id"], fields)
		out := owner.jsonCall(t, "PATCH", path+"/expense", body)
		if out.status != 200 {
			t.Fatal(out.status, out.body)
		}
		return out.json(t)
	}
	note := edit(`"note":"  Cash  "`)
	if note["note"] != "Cash" || note["amountBase"] != 10.0 || note["exchangeRate"] != firstExpense["exchangeRate"] {
		t.Fatalf("note changed the price or was not stored: %+v", note)
	}
	renamed := edit(`"description":"Brunch"`)
	if renamed["note"] != "Cash" || renamed["amountBase"] != 10.0 {
		t.Fatalf("unrelated edit changed note or price: %+v", renamed)
	}
	reset := edit(`"note":"","currency":"EUR"`)
	if reset["note"] != nil || reset["exchangeRate"] != nil || reset["amountBase"] != 12.50 {
		t.Fatalf("returning to group currency retained a stale rate: %+v", reset)
	}
	legacy := owner.jsonCall(t, "GET", path+"/export", "")
	statement := owner.jsonCall(t, "GET", path+"/export?view=statement", "")
	if !strings.Contains(legacy.body, `"Paid","Owes","Balance"`) || !strings.Contains(statement.body, `"Paid","Share","Sent","Received","Balance"`) {
		t.Fatal("unexpected CSV headings")
	}
}

func TestEntryInput(t *testing.T) {
	for _, bad := range []any{nil, false, "", "12ea", "1e4", "0x10", "-0.31", 0.0001, "0,0001", "12,30.5", 1e9 + 1} {
		if n, ok := parseEntryAmount(bad); ok {
			t.Errorf("%v unexpectedly parsed as %v", bad, n)
		}
	}
	for raw, want := range map[string]float64{",01": .01, " 12,15 ": 12.15, "1.005": 1.01, "10,004": 10, ".93": .93} {
		if n, ok := parseEntryAmount(raw); !ok || n != want {
			t.Errorf("%q: %v %v", raw, n, ok)
		}
	}
}
