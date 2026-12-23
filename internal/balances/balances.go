// Package balances is src/lib/balances.ts: who owes whom in a trip.
//
// Everything works in whole cents. Ten euros between three people is the case
// that shows why: a third of ten is 3.333…, and rounding each share on its own
// gives 3.33 apiece, a cent short. So a split hands out every cent it was given:
// the remainder goes one cent at a time, largest fraction first.
//
// Only whole cents enter the ledger. Unequal weights use the decimal text
// shared by JSON, SQLite and the browser. When two exact remainders tie,
// preserve the previous release’s priority, then the saved selection order.
package balances

import (
	"math"
	"math/big"
	"sort"
	"strconv"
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
	result := make(map[string]float64, len(weights))
	if len(weights) == 0 || math.IsInf(totalCents, 0) || math.IsNaN(totalCents) {
		return result
	}
	equal := true
	for _, w := range weights {
		if w.w <= 0 || math.IsInf(w.w, 0) || math.IsNaN(w.w) {
			return result
		}
		if w.w != weights[0].w {
			equal = false
		}
	}
	// Most rows split equally. Keep this path allocation-free apart from the result.
	if equal {
		n := float64(len(weights))
		whole := math.Floor(totalCents / n)
		for _, w := range weights {
			result[w.id] = whole
		}
		for i, w := range weights {
			if float64(i) >= totalCents-whole*n {
				break
			}
			result[w.id]++
		}
		return result
	}
	// Scale all decimal weights to one common denominator. DivMod gives the
	// exact remainders to compare, even for unusually large or small ratios.
	decimals := make([]string, len(weights))
	scale := 0
	for i, w := range weights {
		dec := strconv.FormatFloat(w.w, 'f', -1, 64)
		if _, tail, ok := strings.Cut(dec, "."); ok {
			scale = max(scale, len(tail))
		}
		decimals[i] = dec
	}
	units := make([]big.Int, len(weights))
	sum := new(big.Int)
	for i, dec := range decimals {
		whole, fraction, _ := strings.Cut(dec, ".")
		units[i].SetString(whole+fraction+strings.Repeat("0", scale-len(fraction)), 10)
		sum.Add(sum, &units[i])
	}
	// The database stores weights, not the cents that were paid off. For
	// mathematically tied shares only, rank by 0.9.6's original fractions.
	// Otherwise a fully settled €15 at 33.3/66.7 reopens on upgrade. This
	// secondary key can never promote a smaller exact remainder.
	legacySum := 0.0
	for _, w := range weights {
		legacySum += w.w
	}
	type rem struct {
		id       string
		value    *big.Int
		priority float64
	}
	order := make([]rem, len(weights))
	total, _ := new(big.Float).SetFloat64(totalCents).Int(nil)
	left := new(big.Int).Set(total)
	for i, w := range weights {
		numerator := new(big.Int).Mul(total, &units[i])
		q, r := new(big.Int).DivMod(numerator, sum, new(big.Int))
		result[w.id], _ = q.Float64()
		left.Sub(left, q)
		old := float64(totalCents*w.w) / legacySum
		if math.IsInf(old, 0) || math.IsNaN(old) {
			old = 0
		}
		order[i] = rem{w.id, r, old - math.Floor(old)}
	}
	sort.SliceStable(order, func(i, j int) bool {
		if cmp := order[i].value.Cmp(order[j].value); cmp != 0 {
			return cmp > 0
		}
		return order[i].priority > order[j].priority
	})
	for _, part := range order[:left.Int64()] {
		result[part.id]++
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
	return ledger(t, false)
}

// Statement reports original expense totals and the balance after repayments.
// A repayment must never reduce the price of a participant’s share of a bill.
func Statement(t Trip) []Balance { return ledger(t, true) }

// Total uses the exact same cents as the participant ledger.
func Total(t Trip) float64 {
	var cents float64
	for _, e := range t.Expenses {
		cents += ToCents(e.AmountBase)
	}
	return toAmount(cents)
}

func ledger(t Trip, gross bool) []Balance {
	type acc struct{ paid, share, sent, received float64 }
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
			b.sent += cents
		}
		if b := balances[p.To]; b != nil {
			b.received += cents
		}
	}

	out := make([]Balance, 0, len(t.Members))
	for _, id := range t.Members {
		b := balances[id]
		paid, share := b.paid, b.share
		if !gross {
			paid -= b.received
			share -= b.sent
		}
		out = append(out, Balance{
			MemberID:   id,
			TotalPaid:  toAmount(paid),
			TotalShare: toAmount(share),
			Balance:    toAmount(b.paid - b.share + b.sent - b.received),
		})
	}
	return out
}

// CalculateSettlements is calculateSettlements(): a deterministic list of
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
