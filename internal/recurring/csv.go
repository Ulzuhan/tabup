package recurring

import (
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/Ulzuhan/tabup/internal/jsval"
)

// formulaStart is what a spreadsheet would run as a formula.
var formulaStart = regexp.MustCompile(`^[=+\-@\t\r]`)

// safe quotes a cell and neutralises a formula with a leading apostrophe.
func safe(s string) string {
	escaped := strings.ReplaceAll(s, `"`, `""`)
	if formulaStart.MatchString(s) {
		return `"'` + escaped + `"`
	}
	return `"` + escaped + `"`
}

func num(n float64) string { return jsval.ToFixed(n, 2) }

// csvDay is `ms == null ? "" : new Date(ms).toISOString().split("T")[0]`.
func csvDay(ms *float64) (string, error) {
	if ms == nil {
		return "", nil
	}
	d, ok := jsval.ISODay(*ms)
	if !ok {
		return "", errors.New("RangeError: Invalid time value")
	}
	return d, nil
}

// CSV is the body of GET /api/recurring/export: a BOM (so Excel reads UTF-8),
// the charged amount and its monthly and yearly equivalents per row, the
// totals of the active ones, CRLF between lines. now is Date.now(), for
// "Next charge".
func CSV(items []Item, now int64) (string, error) {
	header := []string{"Name", "Amount", "Currency", "Period", "Per month (EUR)", "Per year (EUR)",
		"Category", "Started", "Ended", "Next charge", "Note"}
	hasPauses := false
	for _, it := range items {
		if it.PausedAt != nil {
			hasPauses = true
			header = append(header, "Paused")
			break
		}
	}
	for i, h := range header {
		header[i] = safe(h)
	}
	lines := []string{strings.Join(header, ",")}

	active := 0
	var monthly float64
	for _, it := range items {
		if it.EndedAt == nil && it.PausedAt == nil {
			active++
			monthly += MonthlyEquivalent(it.AmountBase, it.Period)
		}
	}

	for _, it := range items {
		started, err := csvDay(&it.StartedAt)
		if err != nil {
			return "", err
		}
		endedDay, err := csvDay(it.EndedAt)
		if err != nil {
			return "", err
		}
		var next *float64
		if at, ok := NextCharge(it, now); ok {
			f := float64(at)
			next = &f
		}
		nextDay, err := csvDay(next)
		if err != nil {
			return "", err
		}
		note := ""
		if it.Note != nil {
			note = *it.Note
		}
		row := []string{
			safe(it.Name),
			num(it.Amount),
			safe(it.Currency),
			safe(it.Period),
			num(MonthlyEquivalent(it.AmountBase, it.Period)),
			num(YearlyEquivalent(it.AmountBase, it.Period)),
			safe(it.Category),
			safe(started),
			safe(endedDay),
			safe(nextDay),
			safe(note),
		}
		if hasPauses {
			pausedDay, err := csvDay(it.PausedAt)
			if err != nil {
				return "", err
			}
			row = append(row, safe(pausedDay))
		}
		lines = append(lines, strings.Join(row, ","))
	}
	lines = append(lines,
		"",
		safe("Active")+","+strconv.Itoa(active),
		safe("Total per month")+","+num(monthly),
		safe("Total per year")+","+num(monthly*12),
	)
	return "\uFEFF" + strings.Join(lines, "\r\n"), nil
}
