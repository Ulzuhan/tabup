package balances

import (
	"math/rand"
	"reflect"
	"testing"
)

func TestStatementKeepsExpensesSeparateFromRepayments(t *testing.T) {
	ids := []string{"a", "b", "c"}
	trip := Trip{Members: ids, Expenses: []Expense{{AmountBase: 10, PaidBy: "a", SplitAmong: ids}},
		Payments: []Payment{{From: "b", To: "a", AmountBase: 1.1}}}
	want := []Balance{{"a", 10, 3.34, 5.56}, {"b", 0, 3.33, -2.23}, {"c", 0, 3.33, -3.33}}
	if got := Statement(trip); !reflect.DeepEqual(got, want) || Total(trip) != 10 {
		t.Fatalf("after partial payment: %+v", got)
	}
	for _, p := range CalculateSettlements(trip) {
		trip.Payments = append(trip.Payments, Payment{p.From, p.To, p.Amount})
	}
	if rest := CalculateSettlements(trip); len(rest) != 0 {
		t.Fatalf("phantom debt: %+v", rest)
	}
	for i, b := range Statement(trip) {
		if b.Balance != 0 || b.TotalPaid != want[i].TotalPaid || b.TotalShare != want[i].TotalShare {
			t.Fatalf("after settlement: %+v", b)
		}
	}
}

func TestTiedRemaindersDoNotReopenSettledLegacyGroups(t *testing.T) {
	// 0.9.6's suggestion was 10.01. Both halves are exact ties, so keep
	// this choice for the original weights. Newly entered values use units
	// of 1/100 percent instead, also readable by 0.9.6.
	ids := []string{"a", "b"}
	for _, tc := range []struct{ a, b, paid float64 }{
		{33.3, 66.7, 10.01}, {3330, 6670, 10},
	} {
		trip := Trip{Members: ids, Expenses: []Expense{{AmountBase: 15, PaidBy: "a",
			SplitAmong: ids, SplitShares: map[string]float64{"a": tc.a, "b": tc.b}}},
			Payments: []Payment{{From: "b", To: "a", AmountBase: tc.paid}}}
		b := Statement(trip)
		if b[0].Balance != 0 || b[1].Balance != 0 || len(CalculateSettlements(trip)) != 0 ||
			ExpenseShares(trip.Expenses[0])["b"] != tc.paid {
			t.Fatalf("unexpected settlement for %+v: %+v", tc, b)
		}
	}
}

func TestRemainderPriorityCannotOutrankAnUnequalFraction(t *testing.T) {
	for _, pair := range [][2]float64{{1, 3}, {9, 27}, {1e300, 3e300}, {1e-100, 3e-100}, {.09, .26999999999999996}} {
		e := Expense{AmountBase: .02, PaidBy: "b", SplitAmong: []string{"b", "a"}, SplitShares: map[string]float64{"b": pair[0], "a": pair[1]}}
		if got := ExpenseShares(e); got["b"] != .01 || got["a"] != .01 {
			t.Fatalf("%v: %v", pair, got)
		}
	}
}

func TestCentConservationAcrossSplitsAndPartialPayments(t *testing.T) {
	rnd := rand.New(rand.NewSource(121))
	names := []string{"Ada", "Bo", "Cy", "Dee", "Eli", "Fay", "Geo", "Han"}
	for run := 0; run < 1000; run++ {
		n := 2 + rnd.Intn(len(names)-1)
		trip := Trip{Members: names[:n]}
		for j := 0; j < 3; j++ {
			e := Expense{AmountBase: float64(1+rnd.Intn(10000000)) / 100, PaidBy: names[rnd.Intn(n)], SplitShares: map[string]float64{}}
			perm := rnd.Perm(n)
			for _, i := range perm[:1+rnd.Intn(n)] {
				e.SplitAmong = append(e.SplitAmong, names[i])
				if j > 0 {
					e.SplitShares[names[i]] = float64(1+rnd.Intn(10000)) / 100
				}
			}
			sum := 0.
			for _, v := range ExpenseShares(e) {
				sum += ToCents(v)
			}
			if sum != ToCents(e.AmountBase) {
				t.Fatalf("lost cents: %d %+v", run, e)
			}
			trip.Expenses = append(trip.Expenses, e)
			trip.Payments = append(trip.Payments, Payment{names[perm[0]], names[perm[1]], float64(1+rnd.Intn(123456)) / 100})
		}
		var paid, owed, net float64
		for _, b := range Statement(trip) {
			paid += ToCents(b.TotalPaid)
			owed += ToCents(b.TotalShare)
			net += ToCents(b.Balance)
		}
		if paid != owed || paid != ToCents(Total(trip)) || net != 0 {
			t.Fatalf("run %d: %v %v %v", run, paid, owed, net)
		}
		for _, p := range CalculateSettlements(trip) {
			if p.Amount <= 0 || p.From == p.To {
				t.Fatalf("invalid settlement %+v", p)
			}
			trip.Payments = append(trip.Payments, Payment{p.From, p.To, p.Amount})
		}
		for _, b := range Statement(trip) {
			if b.Balance != 0 {
				t.Fatalf("not settled: %d %+v", run, b)
			}
		}
	}
}
