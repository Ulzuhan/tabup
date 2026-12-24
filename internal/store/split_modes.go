package store

import (
	"context"
	"math"

	"github.com/Ulzuhan/tabup/internal/balances"
	"github.com/Ulzuhan/tabup/internal/db"
)

// expense_splits remains the sole source of truth. This optional hint only
// remembers how the person typed the weights (50/50 percentages vs €50/€50
// can be numerically identical). Old databases and clients need no migration.
const splitPrefix = "tabup.split.v1."

func validSplitMode(mode string, sum, amount float64) bool {
	switch mode {
	case "percent":
		return sum == 10000
	case "exact":
		return sum == balances.ToCents(amount)
	case "shares":
		return sum > 0
	}
	return false
}

// A new client sends integer hundredths for the three weighted modes.
// Legacy writes with arbitrary positive proportions remain accepted.
func (in ExpenseInput) ValidSplit() bool {
	if in.SplitMode == "" {
		return true
	}
	if in.SplitMode == "equal" {
		return len(in.SplitShares) == 0
	}
	if len(in.SplitAmong) != len(in.SplitShares) {
		return false
	}
	sum := 0.0
	seen := make(map[string]bool, len(in.SplitAmong))
	for _, id := range in.SplitAmong {
		if seen[id] {
			return false
		}
		seen[id] = true
		w := in.SplitShares[id]
		if w <= 0 || math.Trunc(w) != w || w > 1e11 {
			return false
		}
		sum += w
	}
	return validSplitMode(in.SplitMode, sum, in.Amount)
}

func saveSplitMode(ctx context.Context, q db.Querier, tripID, expenseID, mode string) error {
	key := splitPrefix + tripID + "." + expenseID
	if mode == "" || mode == "equal" {
		_, err := q.ExecContext(ctx, `DELETE FROM app_settings WHERE key=?`, key)
		return err
	}
	_, err := q.ExecContext(ctx, `INSERT INTO app_settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, mode)
	return err
}
