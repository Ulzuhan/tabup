package jsval

import (
	"math"

	"testing"
	"time"
)

// The expected values were printed by Node 24 (TZ=Europe/Madrid for the local
// ones).

func TestNumberToString(t *testing.T) {
	cases := map[float64]string{
		1e21: "1e+21", 1e-7: "1e-7", 123.456: "123.456", 0.30000000000000004: "0.30000000000000004",
		5e-324: "5e-324", 1.5e300: "1.5e+300", 100: "100", 1e20: "100000000000000000000",
		123456789012345680000: "123456789012345680000", -2.5: "-2.5", 0.000001: "0.000001",
		math.Copysign(0, -1): "0", math.NaN(): "NaN", math.Inf(-1): "-Infinity",
	}
	for in, want := range cases {
		if got := NumberToString(in); got != want {
			t.Errorf("String(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestString(t *testing.T) {
	cases := []struct {
		in   any
		want string
	}{
		{nil, "null"}, {true, "true"}, {[]any{"monthly"}, "monthly"},
		{[]any{1.0, nil, []any{"a", "b"}}, "1,,a,b"}, {map[string]any{}, "[object Object]"},
	}
	for _, c := range cases {
		if got := String(c.in); got != c.want {
			t.Errorf("String(%#v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestParseIntAndFloat(t *testing.T) {
	ints := map[string]float64{"1e+21": 1, " 12abc": 12, "31.9": 31, "x": math.NaN(), "": math.NaN(), "+7": 7}
	for in, want := range ints {
		got := ParseInt10(in)
		if got != want && !(math.IsNaN(got) && math.IsNaN(want)) {
			t.Errorf("parseInt(%q) = %v, want %v", in, got, want)
		}
	}
	if got := ParseInt10("-0"); got != 0 || !math.Signbit(got) {
		t.Errorf("parseInt(-0) = %v", got)
	}
	floats := map[string]float64{
		"12.5€": 12.5, " .5e3x": 500, "Infinityx": math.Inf(1), "-.e1": math.NaN(), "1e": 1,
		"1e+": 1, "+1.e2": 100, "undefined": math.NaN(), "1e400": math.Inf(1), "-Infinity": math.Inf(-1),
	}
	for in, want := range floats {
		got := ParseFloat(in)
		if got != want && !(math.IsNaN(got) && math.IsNaN(want)) {
			t.Errorf("parseFloat(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestToFixed(t *testing.T) {
	cases := map[float64]string{
		0.125: "0.13", 1.005: "1.00", math.Copysign(0, -1): "0.00", -0.001: "-0.00", 2.675: "2.67",
		1e21: "1e+21", 31.666666: "31.67", 780: "780.00", -12.345: "-12.35", 0.5: "0.50",
	}
	for in, want := range cases {
		if got := ToFixed(in, 2); got != want {
			t.Errorf("(%v).toFixed(2) = %q, want %q", in, got, want)
		}
	}
}

func TestDate(t *testing.T) {
	madrid, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		t.Skip("no tz database")
	}
	defer func(l *time.Location) { time.Local = l }(time.Local)
	time.Local = madrid

	nan := math.NaN()
	cases := []struct {
		in   string
		want float64
	}{
		{"2024-02-30T12:00:00", 1709290800000}, {"2024-04-31T12:00:00", 1714557600000},
		{"2024-13-01T12:00:00", nan}, {"2024-00-10T12:00:00", nan}, {"2024-01-00T12:00:00", nan},
		{"2025-01-01", 1735689600000}, {"2025-01-01T10:00", 1735722000000}, {"2025-01-01 10:00", 1735722000000},
		{"2025/01/01", 1735686000000}, {"2025", 1735689600000}, {"2025-1-1", 1735686000000},
		{"+002025-01-01", 1735689600000}, {"2025-01-01T24:00", 1735772400000},
		{"2025-01-01T10:00:00.5Z", 1735725600500}, {"2025-01-01T10:00:00.123456Z", 1735725600123},
		{"2025-01-01t10:00z", 1735725600000}, {" 2025-01-01", 1735686000000},
		{"2025-01-01T10:00:00+0100", 1735722000000}, {"2025-01-01T10:00:00+01:00", 1735722000000},
		{"1785764921797", nan}, {"2025-02-30", 1740873600000}, {"2025-01-01T10", nan}, {"2025-01-01T25:00", nan},
		{"2025-01-01 ", 1735686000000}, {"2025-01-01T10:00:00 ", nan}, {"2025-1-1 10:00", 1735722000000},
		{"01/02/2025", 1735772400000}, {"2025/1/1 10:00:00", 1735722000000}, {"2025-01-01Z", 1735689600000},
		{"2025-01-32", nan}, {"2025-02-29", 1740787200000}, {"2025-01-01T10:00:00.Z", nan},
		{"2025-01-01T10:00:60", nan}, {"2025-01-01T10:60", nan}, {"2025-01", 1735689600000},
		{"2025-01-01T23:59:59.9999", 1735772399999}, {"-000001-01-01", -62198755200000},
		{"+275760-09-13", 8640000000000000}, {"+275760-09-14", nan}, {"2025-01-01T10:00:00+24:00", nan},
		{"2025-01-01T10:00:00+23:59", 1735639260000}, {"0000-01-01", -62167219200000},
		{"2025-01-01T24:00:01", nan}, {"2025-01-01T1:00", nan}, {"2025-01-01T10:00+01", nan}, {"20250101", nan},
	}
	for _, c := range cases {
		got, ok := ParseDate(c.in)
		if math.IsNaN(c.want) {
			if ok {
				t.Errorf("Date(%q) = %v, want NaN", c.in, got)
			}
			continue
		}
		if !ok || got != c.want {
			t.Errorf("Date(%q) = %v %v, want %v", c.in, got, ok, c.want)
		}
	}
	if ms, ok := Date(1785764921797.7); !ok || ms != 1785764921797 {
		t.Errorf("Date(number) = %v", ms)
	}
	if ms, ok := Date([]any{2025.0}); !ok || ms != 1735689600000 {
		t.Errorf("Date([2025]) = %v", ms)
	}
	if ms, ok := Date(true); !ok || ms != 1 {
		t.Errorf("Date(true) = %v", ms)
	}
	if _, ok := Date(8.64e15 + 1); ok {
		t.Error("Date beyond the range")
	}
}

func TestISODays(t *testing.T) {
	for ms, want := range map[float64]string{1e15: "+033658-09-27", -1e14: "-001199-02-15", 2.6e14: "+010209-01-27", 1735689600000: "2025-01-01"} {
		if got, ok := ISODay(ms); !ok || got != want {
			t.Errorf("ISODay(%v) = %q", ms, got)
		}
	}
	if _, ok := ISODay(math.NaN()); ok {
		t.Error("ISODay(NaN)")
	}
	defer func(l *time.Location) { time.Local = l }(time.Local)
	time.Local = time.FixedZone("UTC+2", 2*3600)
	if got := LocalISODay(1735686000000); got != "2025-01-01" { // 23:00 UTC on 31 Dec
		t.Errorf("LocalISODay = %q", got)
	}
	if got := LocalISODay(int64(2.6e14)); got != "+010209-01" {
		t.Errorf("LocalISODay far future = %q", got)
	}

}
