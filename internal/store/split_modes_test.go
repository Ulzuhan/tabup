package store

import (
	"github.com/Ulzuhan/tabup/internal/balances"
	"reflect"
	"testing"
)

func TestExpenseSplitModeValidation(t *testing.T) {
	for _, tc := range []struct {
		mode          string
		first, second float64
		ok            bool
	}{
		{"percent", 6667, 3333, true}, {"percent", 6670, 3333, false}, {"percent", 5000.1, 4999.9, false},
		{"exact", 500, 501, true}, {"exact", 500, 500, false}, {"shares", 100, 250, true}, {"shares", 100, 0, false},
		{"other", 1, 1, false}, {"equal", 1, 1, false}, {"", .009, 1.301, true},
	} {
		in := ExpenseInput{Amount: 10.01, SplitAmong: []string{"a", "b"}, SplitMode: tc.mode, SplitShares: map[string]float64{"a": tc.first, "b": tc.second}}
		if in.ValidSplit() != tc.ok {
			t.Fatalf("invalid result for %+v", tc)
		}
	}
	valid := ExpenseInput{Amount: 10, SplitMode: "equal", SplitAmong: []string{"a", "b"}}
	if !valid.ValidSplit() {
		t.Fatal("equal split with no weights refused")
	}
	valid.SplitMode = "shares"
	valid.SplitShares = map[string]float64{"a": 100, "x": 100}
	if valid.ValidSplit() {
		t.Fatal("unknown participant accepted")
	}
	valid.SplitAmong = []string{"a", "a"}
	if valid.ValidSplit() {
		t.Fatal("duplicate participant accepted")
	}
}

func TestSplitModesSurviveEqualWeightsAndKeepLegacyAmounts(t *testing.T) {
	db := openDB(t)
	owner := addUser(t, db, "Ada", "ada@example.com", "user")
	trip := newTrip(t, db, owner, "Ada", "Pau")
	a, b := trip.Members[0].ID, trip.Members[1].ID
	first := ExpenseInput{Description: "Ticket", Amount: 100, Currency: "EUR", AmountBase: 100, PaidBy: a, SplitAmong: []string{b, a}, SplitShares: map[string]float64{a: 5000, b: 5000}, SplitMode: "percent", Category: "food", Date: 2, RateAvailable: true, CreatedBy: owner}
	row := must[*Expense](t)(AddExpense(ctx, db, trip.ID, first))
	read := func() *Trip { return must[*Trip](t)(GetTrip(ctx, db, trip.ID)) }
	start := read()
	for _, method := range []string{"percent", "exact", "shares"} {
		in := first
		in.SplitMode = method
		updated := must[*Expense](t)(UpdateExpense(ctx, db, trip.ID, row.ID, in))
		now := read()
		if len(now.Expenses) != 1 || updated.SplitMode != method || now.Expenses[0].SplitMode != method || !reflect.DeepEqual(now.Expenses[0].SplitShares.Map(), first.SplitShares) || !reflect.DeepEqual(now.Expenses[0].SplitAmong, first.SplitAmong) {
			t.Fatalf("lost split %q: %+v", method, now.Expenses)
		}
		if !reflect.DeepEqual(balances.Statement(start.Maths()), balances.Statement(now.Maths())) {
			t.Fatal("display mode changed the statement")
		}
	}
	// Simulate changing weights in the preceding release. An inconsistent
	// hint is never allowed to override the actual split.
	first.SplitMode = "exact"
	must[*Expense](t)(UpdateExpense(ctx, db, trip.ID, row.ID, first))
	if _, err := db.Exec(`UPDATE expense_splits SET share=2 WHERE expense_id=? AND member_id=?`, row.ID, a); err != nil {
		t.Fatal(err)
	}
	if r := read().Expenses[0]; r.SplitMode != "" || r.SplitShares.Map()[a] != 2 {
		t.Fatalf("legacy split discarded: %+v", r)
	}
	must[bool](t)(DeleteExpense(ctx, db, trip.ID, row.ID))
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM app_settings WHERE key=?`, splitPrefix+trip.ID+"."+row.ID).Scan(&n); err != nil || n != 0 {
		t.Fatal("orphan hint", n, err)
	}
}
