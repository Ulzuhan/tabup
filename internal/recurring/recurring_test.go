package recurring

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ulzuhan/tabup/internal/apierr"
	"github.com/Ulzuhan/tabup/internal/db"
)

// ─── scripts/test-recurring.mts, case for case ──────────────────────

// d is `new Date(s + "T12:00:00").getTime()`: local noon.
func d(s string) float64 {
	t, err := time.ParseInLocation("2006-01-02T15:04:05", s+"T12:00:00", time.Local)
	if err != nil {
		panic(err)
	}
	return float64(t.UnixMilli())
}

// dayOf is `new Date(ms).toISOString().slice(0, 10)`.
func dayOf(ms int64, ok bool) string {
	if !ok {
		return "null"
	}
	return time.UnixMilli(ms).UTC().Format("2006-01-02")
}

func round2(f float64) float64 { return math.Round(f*100) / 100 }

func ptr(f float64) *float64 { return &f }

func base() Item {
	return Item{ID: "1", Name: "x", Amount: 10, Currency: "EUR", Category: "other", ChargeDay: 1, StartedAt: d("2024-01-01")}
}

func with(f func(*Item)) Item {
	it := base()
	f(&it)
	return it
}

func TestMonthlyEquivalent(t *testing.T) {
	if got := MonthlyEquivalent(12.99, "monthly"); got != 12.99 {
		t.Errorf("mensual 12,99: %v", got)
	}
	if got := round2(MonthlyEquivalent(380, "yearly")); got != 31.67 {
		t.Errorf("anual 380 -> /12: %v", got)
	}
	if got := MonthlyEquivalent(60, "quarterly"); got != 20 {
		t.Errorf("trimestral 60 -> /3: %v", got)
	}
	if got := round2(MonthlyEquivalent(10, "weekly")); got != 43.33 {
		t.Errorf("semanal 10 -> 43,33: %v", got)
	}
}

func TestShortMonths(t *testing.T) {
	day31 := with(func(i *Item) { i.AmountBase, i.Period, i.ChargeDay = 10, "monthly", 31 })
	for from, want := range map[string]string{"2026-01-05": "2026-01-31", "2026-02-05": "2026-02-28", "2026-04-05": "2026-04-30"} {
		if got := dayOf(NextCharge(day31, int64(d(from)))); got != want {
			t.Errorf("31st from %s: %s, want %s", from, got, want)
		}
	}
}

func TestYearly(t *testing.T) {
	yearly := with(func(i *Item) {
		i.AmountBase, i.Period, i.ChargeDay, i.ChargeMonth, i.StartedAt = 380, "yearly", 15, ptr(3), d("2023-03-15")
	})
	if got := dayOf(NextCharge(yearly, int64(d("2026-05-01")))); got != "2027-03-15" {
		t.Errorf("próximo cobro tras marzo: %s", got)
	}
	if got := dayOf(NextCharge(yearly, int64(d("2026-01-10")))); got != "2026-03-15" {
		t.Errorf("antes de marzo, este año: %s", got)
	}
}

func TestQuarterlyFromFebruary(t *testing.T) {
	q := with(func(i *Item) { i.AmountBase, i.Period, i.ChargeDay, i.StartedAt = 60, "quarterly", 10, d("2026-02-10") })
	if got := dayOf(NextCharge(q, int64(d("2026-03-01")))); got != "2026-05-10" {
		t.Errorf("siguiente tras febrero: %s", got)
	}
	if got := dayOf(NextCharge(q, int64(d("2026-06-01")))); got != "2026-08-10" {
		t.Errorf("siguiente tras mayo: %s", got)
	}
}

func TestCancelled(t *testing.T) {
	c := with(func(i *Item) { i.AmountBase, i.Period, i.EndedAt = 9.99, "monthly", ptr(d("2026-07-01")) })
	if !ActiveAt(c, int64(d("2026-06-01"))) {
		t.Error("activo antes de cancelar")
	}
	if ActiveAt(c, int64(d("2026-08-01"))) {
		t.Error("inactivo después")
	}
	if got := dayOf(NextCharge(c, int64(d("2026-08-01")))); got != "null" {
		t.Errorf("sin próximo cobro: %s", got)
	}
}

func TestWhatAMonthReallyCost(t *testing.T) {
	items := []Item{
		with(func(i *Item) { i.ID, i.Name, i.AmountBase, i.Period, i.ChargeDay = "n", "Netflix", 12.99, "monthly", 5 }),
		with(func(i *Item) {
			i.ID, i.Name, i.AmountBase, i.Period, i.ChargeDay, i.ChargeMonth, i.StartedAt = "s", "Seguro", 380, "yearly", 15, ptr(3), d("2023-03-15")
		}),
	}
	if got := round2(ChargedInMonth(items, 2026, 2)); got != 392.99 {
		t.Errorf("marzo lleva el seguro: %v", got)
	}
	if got := round2(ChargedInMonth(items, 2026, 3)); got != 12.99 {
		t.Errorf("abril solo Netflix: %v", got)
	}
}

func TestNextThirtyDays(t *testing.T) {
	weekly := with(func(i *Item) { i.AmountBase, i.Period, i.StartedAt = 5, "weekly", d("2026-08-01") })
	if got := len(Upcoming([]Item{weekly}, 30, int64(d("2026-08-01")))); got != 5 {
		t.Errorf("semanal aparece 5 veces en 30 días: %d", got)
	}
}

func TestTotalsAndCategories(t *testing.T) {
	at := int64(d("2026-06-01"))
	items := []Item{
		with(func(i *Item) { i.AmountBase, i.Period, i.Category = 12, "monthly", "food" }),
		with(func(i *Item) { i.AmountBase, i.Period, i.Category = 120, "yearly", "health" }),
		with(func(i *Item) { i.AmountBase, i.Period, i.Category = 30, "quarterly", "food" }),
		with(func(i *Item) {
			i.AmountBase, i.Period, i.Category, i.EndedAt = 99, "monthly", "other", ptr(d("2025-01-01"))
		}),
	}
	if got := MonthlyTotal(items, at); got != 32 {
		t.Errorf("monthly total %v", got)
	}
	cats := ByCategory(items, at)
	if len(cats) != 2 || cats[0].Category != "food" || cats[0].Monthly != 22 || cats[1].Monthly != 10 {
		t.Errorf("by category %+v", cats)
	}
	if !ActiveInMonth(items[3], 2024, 11) || ActiveInMonth(items[3], 2025, 1) {
		t.Error("active in month")
	}
}

// ─── Validation (src/app/api/recurring/route.ts) ────────────────────

func TestParse(t *testing.T) {
	now := int64(1_780_000_000_000)
	body := func(js string) map[string]any {
		var m map[string]any
		if err := json.Unmarshal([]byte(js), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	refusals := map[string]apierr.Code{
		`{}`:             apierr.NameRequired,
		`{"name":"   "}`: apierr.NameRequired,
		`{"name":"` + strings.Repeat("x", 101) + `"}`:                             apierr.NameRequired,
		`{"name":"a","amount":"9zzz"}`:                                            apierr.AmountRange,
		`{"name":"a","amount":0}`:                                                 apierr.AmountRange,
		`{"name":"a","amount":1e10}`:                                              apierr.AmountRange,
		`{"name":"a","amount":true}`:                                              apierr.AmountRange,
		`{"name":"a","amount":"","currency":"EUR"}`:                               apierr.AmountRange,
		`{"name":"a","amount":5,"currency":"XXX"}`:                                apierr.InvalidCurrency,
		`{"name":"a","amount":5,"period":"daily"}`:                                apierr.InvalidPeriod,
		`{"name":"a","amount":5,"period":1}`:                                      apierr.InvalidPeriod,
		`{"name":"a","amount":5,"startedAt":"soon"}`:                              apierr.InvalidDate,
		`{"name":"a","amount":5,"startedAt":"2025-01-02","endedAt":"2025-01-01"}`: apierr.InvalidDate,
		`{"name":"a","amount":5,"endedAt":{}}`:                                    apierr.InvalidDate,
	}
	for js, want := range refusals {
		if _, got := Parse(body(js), now); got != want {
			t.Errorf("%s: %q, want %q", js, got, want)
		}
	}

	in, code := Parse(body(`{"name":" Alquiler ","amount":"12,50","currency":"USD","period":["yearly"],
		"chargeDay":"31.9","chargeMonth":0,"category":"health","startedAt":"2025-01-01",
		"endedAt":1785764921797.9,"note":"  `+strings.Repeat("n", 400)+` "}`), now)
	if code != "" {
		t.Fatal(code)
	}
	if in.Name != "Alquiler" || in.Amount != 12.5 || in.AmountBase != 12.5 || in.Currency != "USD" ||
		in.Period != "yearly" || in.ChargeDay != 31 || in.ChargeMonth == nil || *in.ChargeMonth != 1 ||
		in.Category != "health" || in.StartedAt != 1735689600000 || in.EndedAt == nil ||
		*in.EndedAt != 1785764921797 || in.Note == nil || len(*in.Note) != 300 {
		t.Errorf("parsed %+v", in)
	}

	in, code = Parse(body(`{"name":"a","amount":5,"chargeDay":-4,"category":"spaceships","startedAt":0,"endedAt":"","note":"  "}`), now)
	if code != "" || in.ChargeDay != 1 || in.ChargeMonth != nil || in.Category != "other" || in.StartedAt != now ||
		in.EndedAt != nil || in.Note != nil || in.Period != "monthly" || in.Currency != "EUR" {
		t.Errorf("defaults %+v %q", in, code)
	}
	in, _ = Parse(body(`{"name":"a","amount":5,"chargeDay":1e21,"chargeMonth":"13"}`), now)
	if in.ChargeDay != 1 || *in.ChargeMonth != 12 {
		t.Errorf("parseInt of 1e+21 is 1, of 13 is clamped: %+v", in)
	}
}

// ─── Rows and the export ────────────────────────────────────────────

func TestStoreAndExport(t *testing.T) {
	sqlDB, err := db.Open(filepath.Join(t.TempDir(), "tabup.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	ctx := context.Background()
	if err := db.Migrate(ctx, sqlDB, nil); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"ana", "bob"} {
		if _, err := sqlDB.Exec(`INSERT INTO users (id, email, name, password_hash, created_at) VALUES (?, ?, ?, 'x', 0)`, u, u+"@x", u); err != nil {
			t.Fatal(err)
		}
	}
	note := "=HYPERLINK(\"http://evil\")"
	ended := int64(1_700_000_000_000)
	month := int64(3)
	inputs := []Input{
		{Name: "Netflix", Amount: 12.99, Currency: "EUR", AmountBase: 12.99, Period: "monthly", ChargeDay: 5, Category: "other", StartedAt: 1_735_689_600_000},
		{Name: "Gym, \"pro\"", Amount: 40, Currency: "EUR", AmountBase: 40, Period: "monthly", ChargeDay: 1, Category: "health", StartedAt: 1_735_689_600_000, EndedAt: &ended},
		{Name: "Seguro", Amount: 380, Currency: "USD", AmountBase: 350.5, Period: "yearly", ChargeDay: 15, ChargeMonth: &month, Category: "other", StartedAt: 1_678_838_400_000, Note: &note},
	}
	var first *Item
	for _, in := range inputs {
		it, err := Add(ctx, sqlDB, "ana", in)
		if err != nil || it == nil {
			t.Fatal(err)
		}
		if first == nil {
			first = it
		}
	}
	raw, _ := json.Marshal(first)
	if want := `{"id":"` + first.ID + `","name":"Netflix","amount":12.99,"currency":"EUR","amountBase":12.99,"period":"monthly","chargeDay":5,"chargeMonth":null,"category":"other","startedAt":1735689600000,"endedAt":null,"note":null}`; string(raw) != want {
		t.Errorf("item JSON\n got %s\nwant %s", raw, want)
	}

	items, err := List(ctx, sqlDB, "ana")
	if err != nil || len(items) != 3 {
		t.Fatal(err, len(items))
	}
	if items[0].Name != "Seguro" || items[1].Name != "Netflix" || items[2].Name != "Gym, \"pro\"" {
		t.Errorf("order: %s, %s, %s", items[0].Name, items[1].Name, items[2].Name)
	}
	if others, _ := List(ctx, sqlDB, "bob"); len(others) != 0 {
		t.Error("bob sees ana's rows")
	}
	if ok, _ := Update(ctx, sqlDB, "bob", first.ID, inputs[0]); ok {
		t.Error("bob updated ana's row")
	}
	changed := inputs[0]
	changed.Name = "Netflix 4K"
	if ok, _ := Update(ctx, sqlDB, "ana", first.ID, changed); !ok {
		t.Error("ana could not update")
	}
	if ok, _ := Delete(ctx, sqlDB, "bob", first.ID); ok {
		t.Error("bob deleted ana's row")
	}

	now := int64(1_780_000_000_000) // 2026-05-28
	csv, err := CSV(items, now)
	if err != nil {
		t.Fatal(err)
	}
	want := "\uFEFF" + strings.Join([]string{
		`"Name","Amount","Currency","Period","Per month (EUR)","Per year (EUR)","Category","Started","Ended","Next charge","Note"`,
		`"Seguro",380.00,"USD","yearly",29.21,350.50,"other","2023-03-15","","2027-03-15","'=HYPERLINK(""http://evil"")"`,
		`"Netflix",12.99,"EUR","monthly",12.99,155.88,"other","2025-01-01","","2026-06-05",""`,
		`"Gym, ""pro""",40.00,"EUR","monthly",40.00,480.00,"health","2025-01-01","2023-11-14","",""`,
		``,
		`"Active",2`,
		`"Total per month",42.20`,
		`"Total per year",506.38`,
	}, "\r\n")
	if csv != want {
		t.Errorf("csv\n got %q\nwant %q", csv, want)
	}

	if ok, _ := Delete(ctx, sqlDB, "ana", first.ID); !ok {
		t.Error("ana could not delete")
	}
	if ok, _ := Delete(ctx, sqlDB, "ana", 5.0); ok {
		t.Error("a number id deleted something")
	}
}

// TestParityWithTypeScript replays 400 random items through the maths of
// src/lib/recurring.ts, whose answers were recorded in testdata (generated
// with Node 24 importing the .ts file directly).
func TestParityWithTypeScript(t *testing.T) {
	raw, err := os.ReadFile("testdata/ts-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Item     Item
		From     int64
		Year     int
		Month    int
		Next     *int64
		Charged  float64
		Upcoming []int64
		Monthly  float64
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for i, c := range cases {
		next, ok := NextCharge(c.Item, c.From)
		if ok && (!ActiveAt(c.Item, next) || next < c.From) {
			t.Errorf("case %d: next charge is outside the active interval", i)
		}
		if ok != (c.Next != nil) || (ok && next != *c.Next) {
			t.Errorf("case %d nextCharge: %d %v, want %v", i, next, ok, c.Next)
		}
		if got := ChargedInMonth([]Item{c.Item}, c.Year, c.Month); got != c.Charged {
			t.Errorf("case %d chargedInMonth: %v, want %v", i, got, c.Charged)
		}
		var ats []int64
		for _, ch := range Upcoming([]Item{c.Item}, 60, c.From) {
			ats = append(ats, ch.At)
		}
		if len(ats) != len(c.Upcoming) || !slices.Equal(ats, c.Upcoming) && len(ats) > 0 {
			t.Errorf("case %d upcoming: %v, want %v", i, ats, c.Upcoming)
		}
		if got := MonthlyTotal([]Item{c.Item}, c.From); got != c.Monthly {
			t.Errorf("case %d monthlyTotal: %v, want %v", i, got, c.Monthly)
		}
	}
}

// Both suites read the same independently specified dates.
func TestChargeCalendar(t *testing.T) {
	var cases []struct {
		Period, Start, FromDate, End, Next string
		Day, Total                         float64
		Count                              int
	}
	raw, err := os.ReadFile("testdata/calendar.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &cases); err != nil || len(cases) == 0 {
		t.Fatal("calendar", err)
	}
	instant := func(s string) time.Time {
		t.Helper()
		if len(s) == 10 {
			s += "T00:00:00Z"
		}
		dt, e := time.Parse(time.RFC3339, s)
		if e != nil {
			t.Fatal(e)
		}
		return dt
	}
	for _, c := range cases {
		from := instant(c.FromDate)
		it := Item{Period: c.Period, StartedAt: float64(instant(c.Start).UnixMilli()), ChargeDay: c.Day, AmountBase: 30}
		if c.End != "" {
			it.EndedAt = ptr(float64(instant(c.End).UnixMilli()))
		}
		got := ""
		if ms, ok := NextCharge(it, from.UnixMilli()); ok {
			got = time.UnixMilli(ms).UTC().Format(time.DateOnly)
		}
		total := ChargedInMonth([]Item{it}, from.Year(), int(from.Month())-1)
		count := len(Upcoming([]Item{it}, 30, from.UnixMilli()))
		if got != c.Next || total != c.Total || count != c.Count {
			t.Errorf("%+v: got next=%s, month=%g, upcoming=%d", c, got, total, count)
		}
	}
}
