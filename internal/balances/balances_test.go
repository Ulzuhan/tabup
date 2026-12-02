package balances

import (
	"encoding/json"
	"math"
	"os"
	"reflect"
	"testing"
)

// golden.json is what src/lib/balances.ts computes for each case
// (testdata/generate.mjs). The Go maths must agree to the cent, and to the
// float: both sides print the same JSON numbers.
type goldenCase struct {
	Name string `json:"name"`
	Trip struct {
		Members  []string `json:"members"`
		Expenses []struct {
			AmountBase  float64            `json:"amountBase"`
			PaidBy      string             `json:"paidBy"`
			SplitAmong  []string           `json:"splitAmong"`
			SplitShares map[string]float64 `json:"splitShares"`
		} `json:"expenses"`
		Payments []Payment `json:"payments"`
	} `json:"trip"`
	Balances    []Balance            `json:"balances"`
	Settlements []Settlement         `json:"settlements"`
	Shares      []map[string]float64 `json:"shares"`
}

func TestGoldenCasesFromTypeScript(t *testing.T) {
	raw, err := os.ReadFile("testdata/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []goldenCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			trip := Trip{Members: c.Trip.Members, Payments: c.Trip.Payments}
			for _, e := range c.Trip.Expenses {
				trip.Expenses = append(trip.Expenses, Expense{
					AmountBase: e.AmountBase, PaidBy: e.PaidBy, SplitAmong: e.SplitAmong, SplitShares: e.SplitShares,
				})
			}
			if got := CalculateBalances(trip); !reflect.DeepEqual(got, c.Balances) {
				t.Errorf("balances\n got %+v\nwant %+v", got, c.Balances)
			}
			got := CalculateSettlements(trip)
			if len(got) == 0 && len(c.Settlements) == 0 {
				got = c.Settlements
			}
			if !reflect.DeepEqual(got, c.Settlements) {
				t.Errorf("settlements\n got %+v\nwant %+v", got, c.Settlements)
			}
			for i, e := range trip.Expenses {
				if got := ExpenseShares(e); !reflect.DeepEqual(got, c.Shares[i]) {
					t.Errorf("shares of expense %d\n got %v\nwant %v", i, got, c.Shares[i])
				}
			}
		})
	}
}

// The point of whole cents: whatever the split, the balances sum to zero and
// the settlements clear every one of them.
func TestEveryCentIsAccountedFor(t *testing.T) {
	members := []string{"a", "b", "c", "d", "e", "f", "g"}
	for cents := 1; cents <= 3000; cents += 7 {
		for n := 1; n <= len(members); n++ {
			trip := Trip{Members: members, Expenses: []Expense{{
				AmountBase: float64(cents) / 100, PaidBy: "a", SplitAmong: members[:n],
			}}}
			sum := 0.0
			for _, b := range CalculateBalances(trip) {
				sum += ToCents(b.Balance)
			}
			if sum != 0 {
				t.Fatalf("%d cents among %d: balances sum to %v cents", cents, n, sum)
			}
			paid := map[string]float64{}
			for _, s := range CalculateSettlements(trip) {
				paid[s.From] += ToCents(s.Amount)
				paid[s.To] -= ToCents(s.Amount)
			}
			for _, b := range CalculateBalances(trip) {
				if ToCents(b.Balance)+paid[b.MemberID] != 0 {
					t.Fatalf("%d cents among %d: %s is left with a balance", cents, n, b.MemberID)
				}
			}
		}
	}
}

func TestToCentsRoundsLikeMathRound(t *testing.T) {
	for _, c := range []struct{ in, want float64 }{
		{0.005, 1}, {1.005, 100}, {-0.005, 0}, {-0.125, -12}, {-0.135, -13}, {2.675, 268}, {0.0049999, 0},
	} {
		if got := ToCents(c.in); got != c.want {
			t.Errorf("ToCents(%v) = %v, want %v", c.in, got, c.want)
		}
	}
	if got := toAmount(math.Copysign(0, -1)); math.Signbit(got) {
		t.Error("a negative zero must leave as zero")
	}
}

func TestLocaleCompare(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"a", "b", -1}, {"0f", "f0", -1}, {"9", "a", -1}, {"abc", "abc", 0},
		{"a", "A", -1}, {"A", "b", -1}, {"B", "a", 1}, {"ab", "a", 1},
	} {
		if got := LocaleCompare(c.a, c.b); got != c.want {
			t.Errorf("LocaleCompare(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}
