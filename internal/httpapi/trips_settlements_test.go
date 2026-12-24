package httpapi

import (
	"reflect"
	"strings"
	"testing"
)

func sampleLedger(t *testing.T) (*tripsHarness, string, string, string) {
	t.Helper()
	h := newTripsHarness(t)
	h.signUp("Ana")
	trip := h.groupCall(200, "POST", "/api/trips", groupJSON{"name": "Lisboa", "members": []groupJSON{{"name": "Bea"}}})
	path := "/api/trips/" + trip["id"].(string)
	people := trip["members"].([]any)
	a, b := people[0].(groupJSON)["id"].(string), people[1].(groupJSON)["id"].(string)
	h.groupCall(200, "POST", path+"/expense", groupJSON{"description": "Dinner", "amount": 20.02, "paidBy": a})
	return h, path, a, b
}
func (h *tripsHarness) state(path string) groupJSON { return h.groupCall(200, "GET", path, nil) }
func TestSettlementPaymentsAndReplays(t *testing.T) {
	h, path, a, b := sampleLedger(t)
	ver := func() any { return h.state(path)["version"] }
	data := groupJSON{"from": b, "to": a, "amount": 5, "expectedVersion": ver(), "expectedBase": 5, "method": "cash", "clientId": "stable-id", "date": 1773446400000, "note": "Initial note"}
	in := h.groupCall(200, "POST", path+"/payment", data)
	if h.groupCall(200, "POST", path+"/payment", data)["id"] != in["id"] {
		t.Fatal("duplicated on retry")
	}
	edit := groupJSON{"settlement": "correct", "from": b, "to": a, "amount": 3, "date": 1773446400000, "method": "bank", "expectedVersion": ver(), "expectedBase": 3, "paymentId": in["id"], "reason": "otherReason"}
	h.groupCall(400, "PATCH", path, edit)
	edit["detail"] = "Receipt"
	h.groupCall(200, "PATCH", path, edit)
	h.groupCall(409, "PATCH", path, edit)
	state := h.state(path)
	p := state["payments"].([]any)[0].(groupJSON)
	if p["id"] != in["id"] || p["amountBase"] != 3.0 || p["method"] != "bank" || p["clientId"] != "stable-id" || state["settlements"].([]any)[0].(groupJSON)["amount"] != 7.01 {
		t.Fatal("incorrect revision", state)
	}
	events := state["settlementHistory"].([]any)
	if len(events) != 2 || events[0].(groupJSON)["value"].(groupJSON)["note"] != "Initial note" || events[1].(groupJSON)["detail"] != "Receipt" {
		t.Fatal(events)
	}
	if p := h.groupCall(200, "POST", path+"/payment", data); p["amount"] != 3.0 || p["method"] != "bank" {
		t.Fatal("retry resurrected the old amount")
	}
	edit["settlement"] = "void"
	edit["expectedVersion"] = ver()
	h.groupCall(200, "PATCH", path, edit)
	h.groupCall(409, "POST", path+"/payment", data)
	state = h.state(path)
	if len(state["payments"].([]any)) != 0 || len(state["settlementHistory"].([]any)) != 3 || state["settlements"].([]any)[0].(groupJSON)["amount"] != 10.01 {
		t.Fatal("void not applied once", state)
	}
	for _, n := range []float64{10.02, 10.01} {
		res := 409
		if n == 10.01 {
			res = 200
		}
		h.groupCall(res, "POST", path+"/payment", groupJSON{"from": b, "to": a, "amount": n, "method": "cash", "expectedVersion": ver()})
	}
	h.groupCall(409, "POST", path+"/payment", groupJSON{"from": b, "to": a, "amount": 1, "method": "bank", "expectedVersion": ver()})
	_, _, dump := h.call("GET", "/api/account/export", nil)
	if !strings.Contains(dump, "Receipt") || !strings.Contains(dump, "Initial note") || strings.Contains(dump, "stable-id") {
		t.Fatal("unexpected account export")
	}
}

func TestSettlementStageAndInvites(t *testing.T) {
	h, path, a, b := sampleLedger(t)
	version := func() any { return h.state(path)["version"] }
	close := groupJSON{"settlement": "closeGroup", "expectedVersion": version()}
	h.groupCall(409, "PATCH", path, close)
	h.groupCall(200, "POST", path+"/payment", groupJSON{"from": b, "to": a, "amount": 10, "method": "bank", "expectedVersion": version()})
	close["expectedVersion"] = version()
	h.groupCall(409, "PATCH", path, close) // one cent is still owed
	h.groupCall(200, "POST", path+"/payment", groupJSON{"from": b, "to": a, "amount": .01, "method": "cash", "expectedVersion": version()})
	general := h.groupCall(200, "POST", path+"/invite", nil)["token"]
	h.groupCall(200, "POST", path+"/invite", groupJSON{"action": "issue", "memberId": b})
	state := h.state(path)
	if state["pendingInvites"] != 2.0 {
		t.Fatal(state)
	}
	close["expectedVersion"] = version()
	h.groupCall(409, "PATCH", path, close)
	close["pendingInvites"] = 2
	h.groupCall(200, "PATCH", path, close)
	locked := h.state(path)
	if locked["closedAt"] == nil || locked["pendingInvites"] != nil {
		t.Fatal(locked)
	}
	for _, url := range []string{"expense", "payment", "invite", "comment", "claim", "receipt"} {
		h.groupCall(409, "POST", path+"/"+url, groupJSON{})
	}
	h.groupCall(409, "PATCH", path, groupJSON{"name": "Other"})
	h.groupCall(409, "DELETE", path, nil)
	for _, url := range []string{"expense", "payment", "comment"} {
		h.groupCall(409, "DELETE", path+"/"+url, groupJSON{})
	}
	h.groupCall(404, "POST", "/api/join", groupJSON{"token": general})
	h.groupCall(200, "GET", path+"/export?statement=1", nil)
	if g := h.state("/api/groups")["groups"].([]any)[0].(groupJSON); g["closedAt"] == nil || g["paymentCount"] != 2.0 || g["balance"] != 0.0 {
		t.Fatal(g)
	}
	h.groupCall(200, "PATCH", path, groupJSON{"settlement": "reopen", "expectedVersion": version()})
	h.groupCall(404, "POST", "/api/join", groupJSON{"token": general})
	state = h.state(path)
	if state["closedAt"] != nil || len(state["settlementHistory"].([]any)) != 4 || len(state["expenses"].([]any)) != 1 {
		t.Fatal(state)
	}
	h.groupCall(200, "DELETE", path, nil)
	var left int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM app_settings WHERE key GLOB 'tabup.settle.v1.*'`).Scan(&left); err != nil || left != 0 {
		t.Fatal(err, left)
	}
}

func TestSettlementLegacyPayment(t *testing.T) {
	h, path, a, b := sampleLedger(t)
	tx := groupJSON{"from": b, "to": a, "amount": 120, "currency": "PHP", "clientId": "private-key", "note": "earlier", "date": 1773446400000}
	id := h.groupCall(200, "POST", path+"/payment", tx)["id"]
	// Reproduce the exact v0.12.0 shape: an active row with no method or rate snapshot.
	if _, err := h.db.Exec("DELETE FROM app_settings WHERE key GLOB 'tabup.settle.v1.*'"); err != nil {
		t.Fatal(err)
	}
	start := h.state(path)
	if start["settlementHistory"] != nil {
		t.Fatal("reading a legacy group must not backfill history")
	}
	edit := groupJSON{"settlement": "correct", "paymentId": id, "from": b, "to": a, "amount": 120, "currency": "PHP", "date": 1773446400000, "note": "updated", "method": "", "expectedVersion": start["version"], "expectedBase": 2, "reason": "detailsMistake"}
	h.groupCall(200, "PATCH", path, edit)
	now := h.state(path)
	log := now["settlementHistory"].([]any)
	original := log[0].(groupJSON)["original"].(groupJSON)
	if original["method"] != nil || original["exchangeRate"] != nil || original["clientId"] != nil || original["amountBase"] != 2.0 || original["note"] != "earlier" || original["id"] != id || len(log) != 1 {
		t.Fatal("invalid legacy history", log)
	}
	if !reflect.DeepEqual(now["balances"], start["balances"]) || !reflect.DeepEqual(now["expenses"], start["expenses"]) {
		t.Fatal("repriced a metadata-only edit")
	}
	edit["settlement"] = "void"
	edit["expectedVersion"] = now["version"]
	h.groupCall(200, "PATCH", path, edit)
	h.groupCall(409, "POST", path+"/payment", tx)
	after := h.state(path)
	events := after["settlementHistory"].([]any)
	if len(events) != 2 || events[1].(groupJSON)["original"] != nil || events[1].(groupJSON)["value"].(groupJSON)["note"] != "updated" {
		t.Fatal("history is not append-only", events)
	}
}

func TestSettlementRollback(t *testing.T) {
	h, path, a, b := sampleLedger(t)
	// A failed audit insert must roll back the money, version, tombstone,
	// closure and invitations. Only the temporary test database has this trigger.
	block := func(on bool) {
		stmt := "DROP TRIGGER fail_settlement_log"
		if on {
			stmt = "CREATE TRIGGER fail_settlement_log BEFORE INSERT ON app_settings WHEN NEW.key GLOB 'tabup.settle.v1.*.event.*' BEGIN SELECT RAISE(ABORT,'test audit failure'); END"
		}
		if _, err := h.db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	rejected := func(verb, target string, body groupJSON) {
		before := h.state(path)
		block(true)
		h.groupCall(500, verb, target, body)
		block(false)
		if !reflect.DeepEqual(before, h.state(path)) {
			t.Fatal("failed transaction changed group", body)
		}
	}
	payment := groupJSON{"from": b, "to": a, "amount": 10.01, "method": "cash", "expectedVersion": h.state(path)["version"], "clientId": "rollback-1"}
	rejected("POST", path+"/payment", payment)
	id := h.groupCall(200, "POST", path+"/payment", payment)["id"]
	edit := groupJSON{"from": b, "to": a, "amount": 4, "date": 1773446400000, "method": "bank", "paymentId": id, "expectedVersion": h.state(path)["version"], "reason": "amountMistake", "settlement": "correct"}
	rejected("PATCH", path, edit)
	edit["settlement"] = "void"
	rejected("PATCH", path, edit)
	var n int
	if err := h.db.QueryRow("SELECT count(*) FROM app_settings WHERE key GLOB 'tabup.settle.v1.*.void.*'").Scan(&n); err != nil || n != 0 {
		t.Fatal("void tombstone committed", err, n)
	}
	h.groupCall(200, "POST", path+"/invite", nil)
	stage := groupJSON{"settlement": "closeGroup", "expectedVersion": h.state(path)["version"], "pendingInvites": 1}
	rejected("PATCH", path, stage)
	h.groupCall(200, "PATCH", path, stage)
	stage["settlement"] = "reopen"
	stage["expectedVersion"] = h.state(path)["version"]
	rejected("PATCH", path, stage)
	h.groupCall(200, "PATCH", path, stage)
}

func TestSettlementRoles(t *testing.T) {
	h, path, a, b := sampleLedger(t)
	owner := h.cookie
	id := h.groupCall(200, "POST", path+"/payment", groupJSON{"from": b, "to": a, "amount": 5, "method": "bank", "clientId": "owner-secret", "expectedVersion": h.state(path)["version"]})["id"]
	token := h.groupCall(200, "POST", path+"/invite", nil)["token"]
	h.cookie = ""
	h.signUp("Bea")
	// Being named as the payer is not authority to edit somebody else's entry.
	if code, _, body := h.call("GET", path, nil); (code != 403 && code != 404) || strings.Contains(body, "settlementHistory") {
		t.Fatal("outsider saw the ledger", code)
	}
	h.groupCall(200, "POST", "/api/join", groupJSON{"token": token})
	h.groupCall(200, "POST", path+"/claim", groupJSON{"memberId": b})
	state := h.state(path)
	p := state["payments"].([]any)[0].(groupJSON)
	if p["mine"] != false || p["clientId"] != nil || state["pendingInvites"] != nil {
		t.Fatal("participant received private fields", p)
	}
	edit := groupJSON{"paymentId": id, "settlement": "void", "reason": "duplicatePayment", "expectedVersion": state["version"]}
	h.groupCall(403, "PATCH", path, edit)
	h.groupCall(403, "DELETE", path+"/payment", edit)
	create := groupJSON{"from": b, "to": a, "amount": 5.01, "method": "cash", "clientId": "member-secret", "expectedVersion": state["version"]}
	own := h.groupCall(200, "POST", path+"/payment", create)["id"]
	h.groupCall(403, "PATCH", path, groupJSON{"settlement": "closeGroup", "expectedVersion": h.state(path)["version"]})
	edit["paymentId"] = own
	edit["expectedVersion"] = h.state(path)["version"]
	h.groupCall(200, "PATCH", path, edit)
	h.cookie = owner
	_, _, body := h.call("GET", path, nil)
	if strings.Contains(body, "member-secret") {
		t.Fatal("client ID leaked to group owner")
	}
}
