package httpapi

import (
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func (h *tripsHarness) checkSnapshot(path, viewer, known string, expected int) string {
	h.t.Helper()
	r, err := http.NewRequest("GET", h.ts.URL+path, nil)
	if err != nil {
		h.t.Fatal(err)
	}
	r.Header.Set("Cookie", h.cookie)
	r.Header.Set("X-TabUp-Account", viewer)
	r.Header.Set("X-TabUp-Revision", known)
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		h.t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != expected {
		h.t.Fatalf("%s returned %d, expected %d", path, res.StatusCode, expected)
	}
	version := res.Header.Get("X-TabUp-Revision")
	if expected >= 400 {
		if version != "" {
			h.t.Fatal("Revision exposed on rejected read")
		}
		return ""
	}
	if len(version) != 64 || res.Header.Get("X-TabUp-Account") != viewer || !strings.Contains(res.Header.Get("Cache-Control"), "no-store") {
		h.t.Fatal("Missing reader binding")
	}
	if expected == 204 && (version != known || len(b) != 0) {
		h.t.Fatal("Unchanged revision returned data")
	}
	if expected == 200 && (version == known || len(b) == 0) {
		h.t.Fatal("New view missing")
	}
	return version
}

func TestCheckForUpdates(t *testing.T) {
	h, path, a, _ := sampleLedger(t)
	who := h.state(path)["youAccount"].(string)
	trip := h.checkSnapshot(path, who, "*", 200)
	groups := h.checkSnapshot("/api/groups", who, "*", 200)
	h.checkSnapshot(path, who, trip, 204)
	h.checkSnapshot("/api/groups", who, groups, 204)
	h.checkSnapshot(path, "wrong-reader", trip, 401)
	h.checkSnapshot("/api/groups", "wrong-reader", groups, 401)
	h.groupCall(200, "POST", path+"/expense", groupJSON{"description": "Train", "amount": 12.5, "paidBy": a, "clientId": "station"})
	trip = h.checkSnapshot(path, who, trip, 200)
	groups = h.checkSnapshot("/api/groups", who, groups, 200)
	h.groupCall(200, "PATCH", path+"/preferences", groupJSON{"cover": "forest"})
	h.checkSnapshot(path, who, trip, 200)
	groups = h.checkSnapshot("/api/groups", who, groups, 200)
	h.checkSnapshot("/api/groups", who, groups, 204)
	h.cookie = ""
	h.checkSnapshot(path, who, trip, 401)
	h.checkSnapshot("/api/groups", who, groups, 401)
}

func TestOfflineReplayAfterRemoval(t *testing.T) {
	h, path, a, b := sampleLedger(t)
	body := groupJSON{"description": "Taxi", "amount": 7, "paidBy": a, "clientId": "failed-response"}
	created := h.groupCall(200, "POST", path+"/expense", body)
	h.groupCall(200, "DELETE", path+"/expense", groupJSON{"expenseId": created["id"]})
	before := h.state(path)
	for i := 0; i < 2; i++ {
		r := h.groupCall(409, "POST", path+"/expense", body)
		if r["retired"] != true {
			t.Fatal("Removed entry should never be replayed")
		}
	}
	if !reflect.DeepEqual(before, h.state(path)) {
		t.Fatal("Deleted expense restored by replay")
	}
	// A payment uses its own key namespace. Explicit undo is a new expense.
	h.groupCall(200, "POST", path+"/payment", groupJSON{"amount": 1, "from": b, "to": a, "clientId": "failed-response"})
	body["clientId"] = "undo"
	h.groupCall(200, "POST", path+"/expense", body)
	if len(h.state(path)["expenses"].([]any)) != 2 {
		t.Fatal("Fresh transaction failed")
	}
}

func TestCheckForMetadataChanges(t *testing.T) {
	h, path, payer, _ := sampleLedger(t)
	viewer := h.state(path)["youAccount"].(string)
	author := h.cookie
	h.cookie = ""
	h.signUp("Lea")
	h.cookie = author
	add := func() { h.groupCall(200, "PATCH", path, groupJSON{"addByEmail": "lea@example.com"}) }
	add()
	rows := h.state(path)["members"].([]any)
	member := rows[len(rows)-1].(groupJSON)["id"]
	h.groupCall(200, "PATCH", path, groupJSON{"removeMembers": []any{member}})
	key := h.checkSnapshot(path, viewer, "*", 200)
	add()
	h.checkSnapshot(path, viewer, key, 200)
	first := h.state(path)["expenses"].([]any)[0].(groupJSON)["id"]
	second := h.groupCall(200, "POST", path+"/expense", groupJSON{"description": "Water", "amount": 1, "paidBy": payer})["id"]
	discuss := func(row any) any {
		return h.groupCall(200, "POST", path+"/comment", groupJSON{"expenseId": row, "body": "OK"})["comment"].(groupJSON)["id"]
	}
	note := discuss(first)
	key = h.checkSnapshot(path, viewer, "*", 200)
	h.groupCall(200, "DELETE", path+"/comment", groupJSON{"commentId": note})
	discuss(second)
	key = h.checkSnapshot(path, viewer, key, 200)
	h.checkSnapshot(path, viewer, key, 204)
}

func TestCheckRetiredKey(t *testing.T) {
	h, path, a, b := sampleLedger(t)
	user := h.state(path)["youAccount"].(string)
	verify := func(label string, want bool) {
		t.Helper()
		request, err := http.NewRequest(http.MethodGet, h.ts.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Cookie", h.cookie)
		request.Header.Set("X-TabUp-Account", user)
		request.Header.Set("X-TabUp-Fresh", "1")
		request.Header.Set("X-TabUp-Pending", label)
		result, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer result.Body.Close()
		if result.StatusCode != 200 || (result.Header.Get("X-TabUp-Retired") == "1") != want {
			t.Fatalf("wrong status for %q, wanted retired %v, got %d %q", label, want, result.StatusCode, result.Header.Get("X-TabUp-Retired"))
		}
	}
	payment := h.groupCall(200, "POST", path+"/payment", groupJSON{"from": b, "to": a, "amount": 1, "clientId": "gone"})
	verify("payment:gone", false)
	h.groupCall(200, "PATCH", path, groupJSON{"settlement": "void", "reason": "notPaid", "paymentId": payment["id"], "expectedVersion": h.state(path)["version"]})
	verify("payment:gone", true)
	verify("expense:gone", false)
	row := h.groupCall(200, "POST", path+"/expense", groupJSON{"description": "Test", "paidBy": a, "amount": 1, "clientId": "removed"})
	h.groupCall(200, "DELETE", path+"/expense", groupJSON{"expenseId": row["id"]})
	verify("expense:removed", true)
	verify("expense:other", false)
}
