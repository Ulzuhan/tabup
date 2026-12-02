package recurring

import (
	"math"
	"slices"
	"strings"

	"github.com/Ulzuhan/tabup/internal/apierr"
	"github.com/Ulzuhan/tabup/internal/jsstr"
	"github.com/Ulzuhan/tabup/internal/jsval"
	"github.com/Ulzuhan/tabup/internal/model"
)

// Parse is parseBody() of src/app/api/recurring/route.ts up to, not
// including, the conversion to euros: the caller converts when Currency is
// not EUR (AmountBase is Amount until then). The code is "" when the body is
// valid; otherwise it is the refusal, answered with 400.
//
// The JavaScript conversions are kept: `String(body.period ?? "monthly")`
// takes ["monthly"] for "monthly", `parseInt(String(x), 10) || 1` takes
// "31.9" for 31, and dates go through `new Date(x)`.
func Parse(body map[string]any, now int64) (Input, apierr.Code) {
	var in Input

	name, _ := body["name"].(string)
	name = jsstr.Trim(name)
	if name == "" || jsstr.Len(name) > 100 {
		return in, apierr.NameRequired
	}
	in.Name = name

	amount, ok := ParseAmount(body["amount"])
	if !ok {
		return in, apierr.AmountRange
	}
	in.Amount = amount

	in.Currency = "EUR"
	if c, ok := body["currency"].(string); ok {
		in.Currency = c
	}
	if !model.IsCurrency(in.Currency) {
		return in, apierr.InvalidCurrency
	}

	period := "monthly"
	if v := body["period"]; v != nil {
		period = jsval.String(v)
	}
	if !slices.Contains(Periods, period) {
		return in, apierr.InvalidPeriod
	}
	in.Period = period

	in.ChargeDay = clampInt(body["chargeDay"], 31)
	if v := body["chargeMonth"]; v != nil {
		m := clampInt(v, 12)
		in.ChargeMonth = &m
	}

	in.Category = "other"
	if c, ok := body["category"].(string); ok {
		for _, known := range model.Categories {
			if known.ID == c {
				in.Category = c
				break
			}
		}
	}

	in.StartedAt = now
	if v := body["startedAt"]; jsval.Truthy(v) {
		ms, ok := jsval.Date(v)
		if !ok {
			return in, apierr.InvalidDate
		}
		in.StartedAt = int64(ms)
	}
	if v := body["endedAt"]; jsval.Truthy(v) {
		ms, ok := jsval.Date(v)
		if !ok || int64(ms) < in.StartedAt {
			return in, apierr.InvalidDate
		}
		e := int64(ms)
		in.EndedAt = &e
	}

	in.AmountBase = in.Amount
	if note, ok := body["note"].(string); ok && jsstr.Trim(note) != "" {
		n := jsstr.Slice(jsstr.Trim(note), 300)
		in.Note = &n
	}
	return in, ""
}

// clampInt is `Math.min(hi, Math.max(1, parseInt(String(v ?? 1), 10) || 1))`.
func clampInt(v any, hi float64) int64 {
	n := 1.0
	if v != nil {
		n = jsval.ParseInt10(jsval.String(v))
	}
	if math.IsNaN(n) || n == 0 {
		n = 1
	}
	return int64(math.Min(hi, math.Max(1, n)))
}

// ParseAmount is parseAmount() of src/lib/amount.ts: a number, or a string
// that is a whole number with a decimal comma or point; finite, above 0 and
// at most 1e9.
func ParseAmount(raw any) (float64, bool) {
	var n float64
	switch t := raw.(type) {
	case float64:
		n = t
	case string:
		n = jsstr.Number(strings.Replace(jsstr.Trim(t), ",", ".", 1))
	default:
		return 0, false
	}
	if math.IsNaN(n) || math.IsInf(n, 0) || n <= 0 || n > 1e9 {
		return 0, false
	}
	return n, true
}
