package httpapi

import (
	"net/url"
	"strings"
	"testing"
)

type groupJSON = map[string]any

func (h *tripsHarness) groupCall(code int, verb, path string, body any) groupJSON {
	h.t.Helper()
	status, parsed, raw := h.call(verb, path, body)
	if status != code {
		h.t.Fatalf("%s %s: want %d, got %d %s", verb, path, code, status, raw)
	}
	return parsed
}

func TestGroupsProjectionAndVisibility(t *testing.T) {
	h := newTripsHarness(t)
	h.groupCall(401, "GET", "/api/groups", nil)
	h.signUp("Ana")
	owner := h.cookie
	trip := h.groupCall(200, "POST", "/api/trips", groupJSON{
		"name": "Kioto", "currency": "JPY", "members": []groupJSON{{"name": "Bea"}, {"name": "Chen"}}, "cover": "pagoda",
	})
	id := trip["id"].(string)
	path := "/api/trips/" + id
	members := trip["members"].([]any)
	ana, bea, chen := members[0].(groupJSON)["id"].(string), members[1].(groupJSON)["id"].(string), members[2].(groupJSON)["id"].(string)
	for i := 0; i < 7; i++ {
		h.groupCall(200, "POST", path+"/expense", groupJSON{
			"description": "Lunch", "amount": 10.01, "paidBy": ana, "date": 1773446400000,
			"note": "A private note", "splitAmong": []string{ana, bea, chen}, "splitShares": groupJSON{ana: 1, bea: 2, chen: 4},
		})
	}
	h.groupCall(200, "POST", path+"/payment", groupJSON{"from": bea, "to": ana, "amount": 4.95, "date": 1773446400000})
	_, _, before := h.call("GET", path, nil)
	pref := path + "/preferences"
	for _, in := range []groupJSON{{"pinned": true}, {"archived": true}, {"archived": true}, {"cover": "forest"}} {
		h.groupCall(200, "PATCH", pref, in)
	}
	_, _, after := h.call("GET", path, nil)
	if before != after {
		t.Fatalf("group ledger changed after editing personal settings")
	}
	_, view, raw := h.call("GET", "/api/groups", nil)
	if !strings.Contains(raw, "Kioto") || strings.Contains(raw, "private note") || strings.Contains(raw, "@example") || strings.Contains(raw, "receipt") {
		t.Fatal(raw)
	}
	g := view["groups"].([]any)[0].(groupJSON)
	old := h.groupCall(200, "GET", "/api/trips", nil)["trips"].([]any)[0].(groupJSON)
	for k, v := range old {
		if g[k] != v {
			t.Errorf("mismatch on %s: %v vs %v", k, g[k], v)
		}
	}
	if g["balance"] != 55.11 || g["archived"] != true || g["pinned"] != false || g["cover"] != "forest" || g["paymentCount"] != 1.0 {
		t.Errorf("group: %v", g)
	}
	activity := view["activity"].(groupJSON)
	first := activity["items"].([]any)
	next := activity["next"].(string)
	if len(first) != 5 {
		t.Fatalf("first page: %v", activity)
	}
	h.groupCall(200, "POST", path+"/expense", groupJSON{"description": "New", "amount": 1, "paidBy": ana, "date": 1773446401000})
	page := h.groupCall(200, "GET", "/api/groups?before="+url.QueryEscape(next), nil)
	both := append(first, page["items"].([]any)...)
	seen := map[any]bool{}
	for _, item := range both {
		k := item.(groupJSON)["key"]
		if seen[k] {
			t.Fatal("duplicate across activity pages")
		}
		seen[k] = true
	}
	if len(seen) != 8 || page["next"] != nil {
		t.Fatalf("activity pagination: %v", page)
	}
	h.groupCall(400, "GET", "/api/groups?before=bad", nil)

	h.cookie = ""
	h.signUp("Bea")
	h.groupCall(404, "PATCH", pref, groupJSON{"pinned": true})
	view = h.groupCall(200, "GET", "/api/groups", nil)
	if len(view["groups"].([]any)) != 0 || len(view["activity"].(groupJSON)["items"].([]any)) != 0 {
		t.Fatal(view)
	}
	page = h.groupCall(200, "GET", "/api/groups?before="+url.QueryEscape(next), nil)
	if len(page["items"].([]any)) != 0 {
		t.Fatal(page)
	}
	// A grant without a linked seat must not match a name or invent zero.
	if _, err := h.db.Exec(`INSERT INTO trip_access (trip_id,user_id,created_at) SELECT ?,id,1 FROM users WHERE name='Bea'`, id); err != nil {
		t.Fatal(err)
	}
	guest := h.groupCall(200, "GET", "/api/groups", nil)["groups"].([]any)[0].(groupJSON)
	if guest["owned"] != false || guest["archived"] != false || guest["cover"] != "" || guest["balance"] != nil {
		t.Fatal(guest)
	}
	if _, err := h.db.Exec(`UPDATE members SET user_id=(SELECT id FROM users WHERE name='Bea') WHERE id=?`, bea); err != nil {
		t.Fatal(err)
	}
	h.groupCall(200, "PATCH", pref, groupJSON{"cover": "loft", "pinned": true})
	guest = h.groupCall(200, "GET", "/api/groups", nil)["groups"].([]any)[0].(groupJSON)
	if guest["balance"] == nil || guest["balance"] != h.groupCall(200, "GET", "/api/trips", nil)["trips"].([]any)[0].(groupJSON)["balance"] {
		t.Fatal(guest)
	}
	_, _, export := h.call("GET", "/api/account/export", nil)
	if !strings.Contains(export, "loft") || strings.Contains(export, "forest") {
		t.Fatal("export does not respect reader preferences")
	}
	h.cookie = owner
	g = h.groupCall(200, "GET", "/api/groups", nil)["groups"].([]any)[0].(groupJSON)
	if g["cover"] != "forest" || g["archived"] != true || g["pinned"] != false {
		t.Fatal(g)
	}
	h.groupCall(200, "DELETE", path, nil)
	var count int
	if err := h.db.QueryRow(`SELECT count(*) FROM app_settings WHERE key GLOB 'tabup.groups.*'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("orphan preferences: %d %v", count, err)
	}
}

func TestGroupPreferencesValidation(t *testing.T) {
	h := newTripsHarness(t)
	h.signUp("Ana")
	h.groupCall(400, "POST", "/api/trips", groupJSON{"name": "Bad", "cover": "unknown"})
	trip := h.groupCall(200, "POST", "/api/trips", groupJSON{"name": "Empty"})
	pref := "/api/trips/" + trip["id"].(string) + "/preferences"
	for _, body := range []groupJSON{{}, {"owner": "Ana"}, {"archived": 1}, {"pinned": "false"}, {"cover": nil}, {"cover": "url"}, {"archived": true, "pinned": true}} {
		h.groupCall(400, "PATCH", pref, body)
	}
	g := h.groupCall(200, "GET", "/api/groups", nil)["groups"].([]any)[0].(groupJSON)
	if g["balance"] != 0.0 || g["expenseCount"] != 0.0 || g["pinned"] != false || g["archived"] != false {
		t.Fatal(g)
	}
	h.groupCall(200, "PATCH", pref, groupJSON{"archived": true})
	h.groupCall(400, "PATCH", pref, groupJSON{"pinned": true})
	h.groupCall(200, "PATCH", pref, groupJSON{"archived": false, "pinned": true})
	h.groupCall(200, "PATCH", pref, groupJSON{"pinned": false})
}

func TestPrivateRecurringPause(t *testing.T) {
	h := newTripsHarness(t)
	h.signUp("Alex")
	original := h.cookie
	cost := h.groupCall(200, "POST", "/api/recurring", groupJSON{
		"name": "Private Wifi", "amount": "29.90", "period": "monthly", "chargeDay": 25, "currency": "EUR",
		"startedAt": "2024-01-01", "endedAt": "2099-01-01", "note": "Only me",
	})
	id := cost["id"].(string)
	path := "/api/recurring/" + id + "/pause"
	_, _, before := h.call("GET", "/api/recurring", nil)
	h.groupCall(400, "PATCH", path, groupJSON{"paused": "yes"})
	h.groupCall(400, "PATCH", path, groupJSON{"paused": true, "amount": 0})
	h.groupCall(200, "PATCH", path, groupJSON{"paused": true})
	paused := h.groupCall(200, "GET", "/api/recurring", nil)["items"].([]any)[0].(groupJSON)
	if paused["pausedAt"] == nil || paused["amount"] != cost["amount"] || paused["amountBase"] != cost["amountBase"] || paused["endedAt"] != cost["endedAt"] {
		t.Fatalf("wrong paused cost %v", paused)
	}
	h.groupCall(200, "PATCH", path, groupJSON{"paused": true})
	if next := h.groupCall(200, "GET", "/api/recurring", nil)["items"].([]any)[0].(groupJSON)["pausedAt"]; next != paused["pausedAt"] {
		t.Fatal("retried pause moved the date")
	}
	_, _, csv := h.call("GET", "/api/recurring/export", nil)
	if !strings.Contains(csv, `"Paused"`) || !strings.Contains(csv, `"Active",0`) {
		t.Fatal(csv)
	}
	_, _, own := h.call("GET", "/api/account/export", nil)
	if !strings.Contains(own, "pausedAt") {
		t.Fatal("missing private state")
	}
	h.cookie = ""
	h.signUp("Ines")
	for _, url := range []string{"/api/groups", "/api/recurring", "/api/recurring/export", "/api/account/export"} {
		status, _, raw := h.call("GET", url, nil)
		if status != 200 || strings.Contains(raw, "Private Wifi") || strings.Contains(raw, "Only me") || strings.Contains(raw, id) {
			t.Fatal(url)
		}
	}
	h.groupCall(404, "PATCH", path, groupJSON{"paused": false})
	h.cookie = original
	h.groupCall(200, "PATCH", path, groupJSON{"paused": false})
	_, _, after := h.call("GET", "/api/recurring", nil)
	if before != after {
		t.Fatalf("resume changed recurring cost: %s %s", before, after)
	}
	h.groupCall(200, "PATCH", path, groupJSON{"paused": true})
	h.groupCall(200, "DELETE", "/api/recurring", groupJSON{"id": id})
	var count int
	if err := h.db.QueryRow(`SELECT count(*) FROM app_settings WHERE key GLOB 'tabup.pause.*'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("orphan pauses: %d %v", count, err)
	}
}
