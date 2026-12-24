// Package recurring is src/lib/recurring.ts (the maths of standing costs),
// the recurring part of src/lib/store.ts (one person's rows, always scoped by
// user), the validation of src/app/api/recurring/route.ts and the CSV of
// /api/recurring/export.
//
// The maths also runs in the browser, from the TypeScript; both must agree,
// which is why the cases of scripts/test-recurring.mts are this package's
// tests too.
package recurring

import (
	"cmp"
	"slices"
	"time"
)

// Periods is PERIODS.
var Periods = []string{"weekly", "monthly", "quarterly", "yearly"}

const day = int64(86_400_000)

// Item is Recurring / RecurringItem: one standing cost, as the API returns it.
type Item struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Amount      float64  `json:"amount"`
	Currency    string   `json:"currency"`
	AmountBase  float64  `json:"amountBase"`
	Period      string   `json:"period"`
	ChargeDay   float64  `json:"chargeDay"`
	ChargeMonth *float64 `json:"chargeMonth"`
	Category    string   `json:"category"`
	StartedAt   float64  `json:"startedAt"`
	EndedAt     *float64 `json:"endedAt"`
	PausedAt    *float64 `json:"pausedAt,omitempty"`
	Note        *string  `json:"note"`
}

// MonthlyEquivalent is monthlyEquivalent(): a week is 52/12 of a month, not
// a quarter of one.
func MonthlyEquivalent(amountBase float64, period string) float64 {
	switch period {
	case "weekly":
		return (amountBase * 52) / 12
	case "quarterly":
		return amountBase / 3
	case "yearly":
		return amountBase / 12
	default:
		return amountBase
	}
}

// YearlyEquivalent is yearlyEquivalent().
func YearlyEquivalent(amountBase float64, period string) float64 {
	return MonthlyEquivalent(amountBase, period) * 12
}

// A reversible pause stops projected charges. A scheduled end stays intact.
func stoppedAt(it Item, at int64) bool {
	return (it.EndedAt != nil && int64(*it.EndedAt) <= at) || (it.PausedAt != nil && int64(*it.PausedAt) <= at)
}

// ActiveAt is activeAt(): whether it was being paid at a moment.
func ActiveAt(it Item, at int64) bool {
	if int64(it.StartedAt) > at {
		return false
	}
	return !stoppedAt(it, at)
}

// ActiveInMonth is activeInMonth() (month 0-based, as Date.UTC takes it).
func ActiveInMonth(it Item, year, month int) bool {
	first := dateUTC(year, month, 1)
	last := dateUTC(year, month+1, 1) - 1
	if int64(it.StartedAt) > last {
		return false
	}
	return !stoppedAt(it, first)
}

// MonthlyTotal is monthlyTotal().
func MonthlyTotal(items []Item, at int64) float64 {
	var sum float64
	for _, it := range items {
		if ActiveAt(it, at) {
			sum += MonthlyEquivalent(it.AmountBase, it.Period)
		}
	}
	return sum
}

// CategoryTotal is one entry of byCategory().
type CategoryTotal struct {
	Category string
	Monthly  float64
}

// ByCategory is byCategory(): monthly equivalent per category, biggest
// first (ties keep first-seen order, as a stable sort of Object.entries).
func ByCategory(items []Item, at int64) []CategoryTotal {
	var out []CategoryTotal
	index := map[string]int{}
	for _, it := range items {
		if !ActiveAt(it, at) {
			continue
		}
		i, ok := index[it.Category]
		if !ok {
			i = len(out)
			index[it.Category] = i
			out = append(out, CategoryTotal{Category: it.Category})
		}
		out[i].Monthly += MonthlyEquivalent(it.AmountBase, it.Period)
	}
	slices.SortStableFunc(out, func(a, b CategoryTotal) int { return cmp.Compare(b.Monthly, a.Monthly) })
	return out
}

// dateUTC is Date.UTC(year, month, day) for integer arguments: month 0-based,
// both rolling over, and a year of 0–99 read as 1900–1999.
func dateUTC(year, month, d int) int64 {
	if year >= 0 && year <= 99 {
		year += 1900
	}
	return time.Date(year, time.Month(month+1), d, 0, 0, 0, 0, time.UTC).UnixMilli()
}

func utc(ms int64) time.Time { return time.UnixMilli(ms).UTC() }

func floorDiv(a, b int) int {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}

// NextCharge is nextCharge(): the next date an item is charged at or after
// max(startedAt, from), strictly before cancellation, ok=false when there is none. The charge day is clamped to the
// month's length, so the 31st lands on the 28th in February rather than
// rolling into March.
func NextCharge(it Item, from int64) (int64, bool) {
	startedAt := int64(it.StartedAt)
	if stoppedAt(it, from) {
		return 0, false
	}
	earliest := max(startedAt, from)
	start := utc(earliest)
	chargeDay := int(it.ChargeDay)
	clampDay := func(year, month int) int {
		return min(chargeDay, utc(dateUTC(year, month+1, 0)).Day())
	}

	var candidate int64
	switch it.Period {
	case "weekly":
		// Weekly has no calendar day to anchor to; it repeats from the start.
		week := 7 * day
		elapsed := max(0, from-startedAt)
		candidate = startedAt + (elapsed+week-1)/week*week
	case "yearly":
		var month int
		if it.ChargeMonth != nil {
			month = int(*it.ChargeMonth) - 1
		} else {
			month = int(utc(startedAt).Month()) - 1
		}
		year := start.Year()
		candidate = dateUTC(year, month, clampDay(year, month))
		if candidate < earliest {
			year++
			candidate = dateUTC(year, month, clampDay(year, month))
		}
	default:
		step := 1
		if it.Period == "quarterly" {
			step = 3
		}
		year := start.Year()
		month := int(start.Month()) - 1
		// Quarterly repeats from the starting month, not from January.
		if step == 3 {
			base := int(utc(startedAt).Month()) - 1
			month -= (((month - base) % 3) + 3) % 3
		}
		candidate = dateUTC(year, month, clampDay(year, month))
		if candidate < earliest {
			month += step
			year += floorDiv(month, 12)
			month = ((month % 12) + 12) % 12
			candidate = dateUTC(year, month, clampDay(year, month))
		}
	}

	if stoppedAt(it, candidate) {
		return 0, false
	}
	return candidate, true
}

// Charge is UpcomingCharge.
type Charge struct {
	Item Item
	At   int64
}

// Upcoming is upcoming(): everything charged in the next `days`, soonest
// first.
func Upcoming(items []Item, days int, from int64) []Charge {
	until := from + int64(days)*day
	var out []Charge
	for _, it := range items {
		at, ok := NextCharge(it, from)
		for ok && at <= until {
			out = append(out, Charge{it, at})
			next, more := NextCharge(it, at+day)
			if !more || next == at {
				break
			}
			at = next
		}
	}
	slices.SortStableFunc(out, func(a, b Charge) int { return cmp.Compare(a.At, b.At) })
	return out
}

// ChargedInMonth is chargedInMonth(): only the charges that fall inside the
// month (0-based), not the average.
func ChargedInMonth(items []Item, year, month int) float64 {
	first := dateUTC(year, month, 1)
	last := dateUTC(year, month+1, 1) - 1
	var total float64
	for _, it := range items {
		if !ActiveInMonth(it, year, month) {
			continue
		}
		at, ok := NextCharge(it, first)
		for ok && at <= last {
			total += it.AmountBase
			next, more := NextCharge(it, at+day)
			if !more || next == at {
				break
			}
			at = next
		}
	}
	return total
}
