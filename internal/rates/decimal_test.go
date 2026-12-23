package rates

import "testing"

func TestSingleRoundingOfDecimalQuotes(t *testing.T) {
	for _, c := range []struct{ amount, from, to, want float64 }{
		{.82, .8, 1, 1.03}, {1.02, .8, 1, 1.28}, {.01, 160, 1, 0},
		{1.005, 1, 1, 1.01}, {2.675, 1, 1, 2.68}, {10.004, 1, 1, 10},
		{1.25, 1.25, .80, .80}, {12.50, 1.25, 160, 1600}, {.01, 2, 1, .01},
		{1000000000, 1, 1, 1000000000},
	} {
		if got := convertCents(c.amount, c.from, c.to); got != c.want {
			t.Fatalf("convert %+v: got %v", c, got)
		}
	}
}
