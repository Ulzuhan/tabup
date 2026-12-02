package httpapi

import (
	"math"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"
)

// The expected values below were printed by Node 24 (V8), with
// TZ=Europe/Madrid for the forms that mean local time.

func tripsInMadrid(t *testing.T) {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		t.Fatal(err)
	}
	saved := time.Local
	time.Local = loc
	t.Cleanup(func() { time.Local = saved })
}

func TestParseJSDateLikeV8(t *testing.T) {
	tripsInMadrid(t)
	const invalid = math.MinInt64
	for _, c := range []struct {
		in   string
		want int64
	}{
		{"2026-03-14", 1773446400000},
		{"2026-02-30", 1772409600000},
		{"2026-13-01", invalid},
		{"2026-03-14T10:00", 1773478800000},
		{"2026-03-14T24:00", 1773529200000},
		{"2026-03-14T24:00:01", invalid},
		{"2026-03-14T10:00Z", 1773482400000},
		{"2026-03-14T10:00:00.5+02:00", 1773475200500},
		{"2026-03-14t10:00z", 1773482400000},
		{"2026", 1767225600000},
		{"2026-03", 1772323200000},
		{"+002026-03-14", 1773446400000},
		{"2026-03-14 10:00", 1773478800000},
		{"2026/03/14", 1773442800000},
		{"March 14, 2026", 1773442800000},
		{"Sat, 14 Mar 2026 00:00:00 GMT", 1773446400000},
		{"not-a-date", invalid},
		{"nope", invalid},
		{"", invalid},
		{" 2026-03-14 ", 1773442800000},
		{"2026-3-14", 1773442800000},
		{"2026-03-14T10", invalid},
		{"2026-03-14T10:00:00.123456Z", 1773482400123},
		{"2026-07-01T12:00", 1782900000000},
		{"-271821-04-20", -8640000000000000},
		{"+275760-09-13T00:00:00.001Z", invalid},
		{"2026-03-14T10:00:00-05:30", 1773502200000},
	} {
		got, ok := tripParseDate(c.in)
		if !ok {
			got = invalid
		}
		if got != c.want {
			t.Errorf("Date.parse(%q) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestJSDateTimeOfOtherValues(t *testing.T) {
	tripsInMadrid(t)
	const invalid = math.MinInt64
	for _, c := range []struct {
		in   any
		want int64
	}{
		{true, 1}, {false, 0}, {nil, 0}, {[]any{float64(2024)}, 1704067200000}, {[]any{}, invalid},
		{map[string]any{}, invalid}, {1.7, 1}, {-1.7, -1}, {8.64e15, 8640000000000000},
		{8.64e15 + 1, invalid}, {-8.64e15, -8640000000000000},
	} {
		got, ok := tripDateTime(c.in)
		if !ok {
			got = invalid
		}
		if got != c.want {
			t.Errorf("new Date(%v).getTime() = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestToFixed2(t *testing.T) {
	in := []float64{0.125, -0.125, 1.005, math.Copysign(0, -1), 2.675, 10.125, 1e21, 0, 0.5, -0.004, 123456.789,
		0.995, 1.5e-7, 99.995}
	want := []string{"0.13", "-0.13", "1.00", "0.00", "2.67", "10.13", "1e+21", "0.00", "0.50", "-0.00",
		"123456.79", "0.99", "0.00", "100.00"}
	for i, x := range in {
		if got := tripToFixed2(x); got != want[i] {
			t.Errorf("(%v).toFixed(2) = %q, want %q", x, got, want[i])
		}
	}
}

func TestNumberToString(t *testing.T) {
	in := []float64{1e21, 1.5e-7, 0.000001, 123.456, math.Copysign(0, -1), 1e-7, 1 << 53, 0.30000000000000004, -5e-324,
		1.7976931348623157e308}
	want := []string{"1e+21", "1.5e-7", "0.000001", "123.456", "0", "1e-7", "9007199254740992",
		"0.30000000000000004", "-5e-324", "1.7976931348623157e+308"}
	for i, x := range in {
		if got := tripNumberString(x); got != want[i] {
			t.Errorf("String(%v) = %q, want %q", x, got, want[i])
		}
	}
}

func TestISOString(t *testing.T) {
	for ms, want := range map[int64]string{
		0:                     "1970-01-01T00:00:00.000Z",
		-1:                    "1969-12-31T23:59:59.999Z",
		1773446400000:         "2026-03-14T00:00:00.000Z",
		253402300800000:       "+010000-01-01T00:00:00.000Z",
		-62198755200000:       "-000001-01-01T00:00:00.000Z",
		8_640_000_000_000_000: "+275760-09-13T00:00:00.000Z",
	} {
		if got := tripISOString(ms); got != want {
			t.Errorf("toISOString(%d) = %q, want %q", ms, got, want)
		}
	}
}

func TestParseAmount(t *testing.T) {
	for _, c := range []struct {
		in   any
		want float64
		ok   bool
	}{
		{"12,50", 12.5, true}, {"100abc", 0, false}, {"1.2.3", 0, false}, {"", 0, false}, {12.5, 12.5, true},
		{" 50 ", 50, true}, {"0,99", 0.99, true}, {"1,000,5", 0, false}, {-5.0, 0, false}, {1e9, 1e9, true},
		{1e9 + 1, 0, false}, {true, 0, false}, {nil, 0, false}, {"0x10", 16, true}, {"Infinity", 0, false},
	} {
		got, ok := tripParseAmount(c.in)
		if ok != c.ok || got != c.want {
			t.Errorf("tripParseAmount(%#v) = %v, %v; want %v, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestTruthyAndString(t *testing.T) {
	for _, c := range []struct {
		in     any
		truthy bool
		str    string
	}{
		{nil, false, "null"}, {false, false, "false"}, {0.0, false, "0"}, {"", false, ""}, {math.NaN(), false, "NaN"},
		{"x", true, "x"}, {[]any{}, true, ""}, {[]any{1.0, nil, "a"}, true, "1,,a"}, {map[string]any{}, true, "[object Object]"},
	} {
		if got := tripTruthy(c.in); got != c.truthy {
			t.Errorf("Boolean(%#v) = %v", c.in, got)
		}
		if got := tripString(c.in); got != c.str {
			t.Errorf("String(%#v) = %q, want %q", c.in, got, c.str)
		}
	}
}

func TestObjectKeysInJavaScriptOrder(t *testing.T) {
	for _, c := range []struct {
		body string
		want []string
	}{
		{`{"splitShares":{"b":1,"a":2}}`, []string{"b", "a"}},
		{`{"splitShares":{"b":1,"10":2,"2":3,"a":4}}`, []string{"2", "10", "b", "a"}},
		{`{"splitShares":{"b":1,"a":2,"b":3}}`, []string{"b", "a"}},
		{`{"splitShares":{"a":1},"x":{"splitShares":{"z":1}},"splitShares":{"c":1}}`, []string{"c"}},
		{`{"splitShares":[1,2]}`, nil},
		{`{"other":1}`, nil},
	} {
		if got := tripObjectKeys([]byte(c.body), "splitShares"); !reflect.DeepEqual(got, c.want) {
			t.Errorf("tripObjectKeys(%s) = %v, want %v", c.body, got, c.want)
		}
	}
}

func TestBufferBodyLeavesItReadable(t *testing.T) {
	r := httptest.NewRequest("POST", "/api/trips", strings.NewReader(`{"name":"x"}`))
	r.Header.Set("Content-Type", "application/json")
	raw := tripBufferBody(r)
	if string(raw) != `{"name":"x"}` {
		t.Fatalf("raw = %q", raw)
	}
	body, ok := jsonBody(r)
	if !ok || body["name"] != "x" {
		t.Fatalf("jsonBody after tripBufferBody = %v, %v", body, ok)
	}
}
