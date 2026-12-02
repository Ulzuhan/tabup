// Package balances is src/lib/balances.ts: who owes whom in a trip.
//
// Everything works in whole cents. Ten euros between three people is the case
// that shows why: a third of ten is 3.333…, and rounding each share on its own
// gives 3.33 apiece, a cent short. So a split hands out every cent it was given:
// the remainder goes one cent at a time, largest fraction first, ties broken by
// the order the members were given.
//
// The arithmetic is float64 on purpose, step for step what the TypeScript does
// with JavaScript numbers, so both servers (and the browser, which runs the TS
// copy for writes still queued offline) reach the same cent. Products are
// wrapped in float64() wherever an addition follows, so the compiler cannot
// fuse them into an FMA on arm64 and round differently.
package balances

import (
	"math"
	"sort"
	"strings"
)

// Share is one member's weight in an uneven split.
type Share struct {
	MemberID string
	Weight   float64
}

// Expense is what the maths needs of an expense.
type Expense struct {
	AmountBase float64
	PaidBy     string
	SplitAmong []string
	// SplitShares are the weights of an uneven split (nil or empty: even).
	SplitShares map[string]float64
}

// Payment is what the maths needs of a settle-up.
type Payment struct {
	From       string
	To         string
	AmountBase float64
}

// Trip is what the maths needs of a trip: member ids in display order.
type Trip struct {
	Members  []string
	Expenses []Expense
	Payments []Payment
}

// Balance is Balance of src/lib/types.ts.
type Balance struct {
	MemberID   string  `json:"memberId"`
	TotalPaid  float64 `json:"totalPaid"`
	TotalShare float64 `json:"totalShare"`
	Balance    float64 `json:"balance"`
}

// Settlement is Settlement of src/lib/types.ts.
type Settlement struct {
	From   string  `json:"from"`
	To     string  `json:"to"`
	Amount float64 `json:"amount"`
}

// jsRound is Math.round: halves go towards +∞.
func jsRound(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	r := math.Floor(x)
	if x-r >= 0.5 {
		r++
	}
	return r
}

// ToCents is toCents(): Math.round(amount * 100).
func ToCents(amount float64) float64 { return jsRound(float64(amount * 100)) }

// toAmount is toAmount(), with a negative zero made positive (JSON.stringify
// prints -0 as 0; Go would print -0).
func toAmount(cents float64) float64 { return cents/100 + 0 }

type weight struct {
	id string
	w  float64
}

// divideCents splits a whole number of cents by weight, losing none of them.
func divideCents(totalCents float64, weights []weight) map[string]float64 {
	result := map[string]float64{}
	totalWeight := 0.0
	for _, w := range weights {
		totalWeight += w.w
	}
	// NaN is refused too: JavaScript would loop forever on it below, and a NaN
	// weight cannot be stored anyway (validation wants positive finite numbers).
	if !(totalWeight > 0) || len(weights) == 0 {
		return result
	}

	type remainder struct {
		id       string
		fraction float64
		index    int
	}
	remainders := make([]remainder, 0, len(weights))
	handedOut := 0.0
	for index, w := range weights {
		exact := float64(totalCents*w.w) / totalWeight
		whole := math.Floor(exact)
		result[w.id] = whole
		handedOut += whole
		remainders = append(remainders, remainder{w.id, exact - whole, index})
	}

	// b.fraction - a.fraction || a.index - b.index
	sort.SliceStable(remainders, func(i, j int) bool {
		a, b := remainders[i], remainders[j]
		d := b.fraction - a.fraction
		if d != 0 && !math.IsNaN(d) {
			return d < 0
		}
		return a.index < b.index
	})

	left := totalCents - handedOut
	for i := 0; left != 0; i = (i + 1) % len(remainders) {
		step := -1.0
		if left > 0 {
			step = 1
		}
		result[remainders[i].id] += step
		left -= step
	}
	return result
}

// truthyNumber is a JavaScript number's truthiness: neither 0 nor NaN.
func truthyNumber(f float64) bool { return f != 0 && !math.IsNaN(f) }

// splitWeights is splitWeights(): the expense's own weights if uneven,
// otherwise one each.
func splitWeights(e Expense) []weight {
	if len(e.SplitShares) > 0 {
		var named []weight
		for _, id := range e.SplitAmong {
			if w, ok := e.SplitShares[id]; ok && truthyNumber(w) {
				named = append(named, weight{id, w})
			}
		}
		if len(named) > 0 {
			return named
		}
	}
	out := make([]weight, len(e.SplitAmong))
	for i, id := range e.SplitAmong {
		out[i] = weight{id, 1}
	}
	return out
}

// CalculateBalances is calculateBalances(): one entry per member, in member
// order.
func CalculateBalances(t Trip) []Balance {
	type acc struct{ paid, share float64 }
	balances := map[string]*acc{}
	for _, id := range t.Members {
		balances[id] = &acc{}
	}

	for _, e := range t.Expenses {
		cents := ToCents(e.AmountBase)
		if b := balances[e.PaidBy]; b != nil {
			b.paid += cents
		}
		for id, owed := range divideCents(cents, splitWeights(e)) {
			// A split naming somebody who has since been removed keeps their
			// cents out of everyone else's share.
			if b := balances[id]; b != nil {
				b.share += owed
			}
		}
	}

	for _, p := range t.Payments {
		cents := ToCents(p.AmountBase)
		if b := balances[p.From]; b != nil {
			b.share -= cents
		}
		if b := balances[p.To]; b != nil {
			b.paid -= cents
		}
	}

	out := make([]Balance, 0, len(t.Members))
	for _, id := range t.Members {
		b := balances[id]
		out = append(out, Balance{
			MemberID:   id,
			TotalPaid:  toAmount(b.paid),
			TotalShare: toAmount(b.share),
			Balance:    toAmount(b.paid - b.share),
		})
	}
	return out
}

// CalculateSettlements is calculateSettlements(): the shortest list of
// transfers that settles everyone up, biggest debts and credits first.
func CalculateSettlements(t Trip) []Settlement {
	type party struct {
		id    string
		cents float64
	}
	var creditors, debtors []*party
	for _, b := range CalculateBalances(t) {
		c := ToCents(b.Balance)
		if c > 0 {
			creditors = append(creditors, &party{b.MemberID, c})
		} else if c < 0 {
			debtors = append(debtors, &party{b.MemberID, -c})
		}
	}
	byCents := func(list []*party) {
		sort.SliceStable(list, func(i, j int) bool {
			a, b := list[i], list[j]
			if d := b.cents - a.cents; d != 0 {
				return d < 0
			}
			return LocaleCompare(a.id, b.id) < 0
		})
	}
	byCents(creditors)
	byCents(debtors)

	settlements := []Settlement{}
	i, j := 0, 0
	for i < len(debtors) && j < len(creditors) {
		cents := math.Min(debtors[i].cents, creditors[j].cents)
		if cents > 0 {
			settlements = append(settlements, Settlement{
				From:   debtors[i].id,
				To:     creditors[j].id,
				Amount: toAmount(cents),
			})
		}
		debtors[i].cents -= cents
		creditors[j].cents -= cents
		if debtors[i].cents == 0 {
			i++
		}
		if creditors[j].cents == 0 {
			j++
		}
	}
	return settlements
}

// ExpenseShares is expenseShares(): what each participant owes for a single
// expense, keyed by member id.
func ExpenseShares(e Expense) map[string]float64 {
	cents := divideCents(ToCents(e.AmountBase), splitWeights(e))
	out := make(map[string]float64, len(cents))
	for id, c := range cents {
		out[id] = toAmount(c)
	}
	return out
}

// LocaleCompare is String.prototype.localeCompare under ICU's root collation,
// for the strings it is used on here: member ids. For ASCII letters and digits
// that is a case-insensitive comparison first (digits before letters), and
// lower case before upper case only when that is the sole difference. Anything
// else falls back to code-point order, which is what the ids never need.
func LocaleCompare(a, b string) int {
	if !asciiAlnum(a) || !asciiAlnum(b) {
		return strings.Compare(a, b)
	}
	if c := strings.Compare(strings.ToLower(a), strings.ToLower(b)); c != 0 {
		return c
	}
	// Tertiary difference: at the first position that differs in case, the
	// lower-case letter sorts first.
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			if a[i] >= 'a' && a[i] <= 'z' {
				return -1
			}
			return 1
		}
	}
	return 0
}

func asciiAlnum(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return false
		}
	}
	return true
}
