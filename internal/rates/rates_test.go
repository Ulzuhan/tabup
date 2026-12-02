package rates

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type fakeFrankfurter struct {
	srv     *httptest.Server
	calls   atomic.Int64
	paths   []string
	offline atomic.Bool
	delay   time.Duration
}

func newFake(t *testing.T) *fakeFrankfurter {
	f := &fakeFrankfurter{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		f.paths = append(f.paths, r.URL.Path+"?"+r.URL.RawQuery)
		if f.delay > 0 {
			time.Sleep(f.delay)
		}
		if f.offline.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		usd := 1.10
		if strings.HasSuffix(r.URL.Path, "/2025-01-10") {
			usd = 1.03
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"amount": 1, "base": "EUR", "date": "2025-01-10",
			"rates": map[string]float64{"USD": usd, "MXN": 21.5},
		})
	}))
	t.Cleanup(f.srv.Close)
	return f
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newService(t *testing.T, dir string, f *fakeFrankfurter, c *clock) *Service {
	return New(Options{
		Dir: dir, Timeout: time.Second, BaseURL: f.srv.URL + "/v1", Now: c.now,
		Logger: log.New(io.Discard, "", 0),
	})
}

func readFile(t *testing.T, dir string) map[string]json.RawMessage {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, CacheFile))
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestLatestIsFetchedCachedInMemoryAndOnDisk(t *testing.T) {
	dir := t.TempDir()
	f := newFake(t)
	c := &clock{time.Date(2026, 3, 1, 12, 0, 0, 0, time.Local)}
	s := newService(t, dir, f, c)

	table := s.Latest(context.Background())
	if table == nil || !table.Exact || table.FetchedAt != c.t.UnixMilli() || table.Rates["USD"] != 1.10 {
		t.Fatalf("first table: %+v", table)
	}
	if got := f.paths[0]; got != "/v1/latest?from=EUR" {
		t.Errorf("asked for %q", got)
	}
	disk := readFile(t, dir)
	if _, ok := disk["latest"]; !ok {
		t.Errorf("latest not written: %v", disk)
	}

	// Within the hour: from memory, without asking.
	c.t = c.t.Add(59 * time.Minute)
	if table := s.Latest(context.Background()); table == nil || !table.Exact || f.calls.Load() != 1 {
		t.Fatalf("within the hour: %+v, %d calls", table, f.calls.Load())
	}
	// After it: asked again.
	c.t = c.t.Add(2 * time.Minute)
	if table := s.Latest(context.Background()); table == nil || f.calls.Load() != 2 || table.FetchedAt != c.t.UnixMilli() {
		t.Fatalf("after the hour: %+v, %d calls", table, f.calls.Load())
	}
}

func TestOfflineFallsBackToDiskAndSaysWhenStale(t *testing.T) {
	dir := t.TempDir()
	f := newFake(t)
	c := &clock{time.Date(2026, 3, 1, 12, 0, 0, 0, time.Local)}
	newService(t, dir, f, c).Latest(context.Background())
	fetchedAt := c.t.UnixMilli()

	// A restarted server (no memory) that cannot reach Frankfurter.
	f.offline.Store(true)
	c.t = c.t.Add(23 * time.Hour)
	s := newService(t, dir, f, c)
	table := s.Latest(context.Background())
	if table == nil || !table.Exact || table.FetchedAt != fetchedAt {
		t.Fatalf("a day-old table is still exact: %+v", table)
	}
	c.t = c.t.Add(2 * time.Hour)
	table = s.Latest(context.Background())
	if table == nil || table.Exact {
		t.Fatalf("a stale table must be marked: %+v", table)
	}
	conv, err := s.Convert(context.Background(), 100, "EUR", "USD", 0)
	if err != nil || conv.Amount != 110 || conv.RateUsed {
		t.Fatalf("stale conversion: %+v %v", conv, err)
	}
}

func TestNothingAtAllIsNoRate(t *testing.T) {
	f := newFake(t)
	f.offline.Store(true)
	c := &clock{time.Now()}
	s := newService(t, t.TempDir(), f, c)
	if table := s.Latest(context.Background()); table != nil {
		t.Fatalf("invented a table: %+v", table)
	}
	if _, err := s.Convert(context.Background(), 10, "USD", "EUR", 0); !errors.Is(err, ErrNoRate) {
		t.Fatalf("err = %v", err)
	}
	// Same currency never needs a table.
	if conv, err := s.Convert(context.Background(), 10.005, "USD", "USD", 0); err != nil || conv.Amount != 10.01 || !conv.RateUsed {
		t.Fatalf("same currency: %+v %v", conv, err)
	}
}

func TestPastDaysAreKeptForGood(t *testing.T) {
	dir := t.TempDir()
	f := newFake(t)
	c := &clock{time.Date(2026, 3, 1, 12, 0, 0, 0, time.Local)}
	s := newService(t, dir, f, c)
	on := time.Date(2025, 1, 10, 20, 0, 0, 0, time.Local).UnixMilli()

	conv, err := s.Convert(context.Background(), 103, "USD", "EUR", on)
	if err != nil || conv.Amount != 100 || !conv.RateUsed {
		t.Fatalf("past day: %+v %v", conv, err)
	}
	if f.paths[0] != "/v1/2025-01-10?from=EUR" {
		t.Errorf("asked for %q", f.paths[0])
	}
	var hist map[string]map[string]float64
	_ = json.Unmarshal(readFile(t, dir)["historical"], &hist)
	if hist["2025-01-10"]["USD"] != 1.03 {
		t.Fatalf("not kept: %v", hist)
	}

	// Another process, offline: the kept day still converts exactly.
	f.offline.Store(true)
	s2 := newService(t, dir, f, c)
	conv, err = s2.Convert(context.Background(), 103, "USD", "EUR", on)
	if err != nil || conv.Amount != 100 || !conv.RateUsed || f.calls.Load() != 1 {
		t.Fatalf("kept day: %+v %v (%d calls)", conv, err, f.calls.Load())
	}
}

func TestUnknownPastDayUsesTodayMarked(t *testing.T) {
	dir := t.TempDir()
	f := newFake(t)
	c := &clock{time.Date(2026, 3, 1, 12, 0, 0, 0, time.Local)}
	s := newService(t, dir, f, c)
	s.Latest(context.Background())
	f.offline.Store(true)
	on := time.Date(2025, 6, 1, 12, 0, 0, 0, time.Local).UnixMilli()
	conv, err := s.Convert(context.Background(), 100, "EUR", "USD", on)
	if err != nil || conv.Amount != 110 || conv.RateUsed {
		t.Fatalf("fallback: %+v %v", conv, err)
	}
	// A future day is today's table, not history.
	future := time.Date(2027, 1, 1, 12, 0, 0, 0, time.Local).UnixMilli()
	conv, err = s.Convert(context.Background(), 100, "EUR", "USD", future)
	if err != nil || !conv.RateUsed {
		t.Fatalf("future day: %+v %v", conv, err)
	}
}

func TestConversionGoesThroughTheEuro(t *testing.T) {
	f := newFake(t)
	s := newService(t, t.TempDir(), f, &clock{time.Now()})
	conv, err := s.Convert(context.Background(), 110, "USD", "MXN", 0)
	if err != nil || conv.Amount != 2150 {
		t.Fatalf("USD→MXN: %+v %v", conv, err)
	}
	if _, err := s.Convert(context.Background(), 1, "USD", "XXX", 0); !errors.Is(err, ErrNoRate) {
		t.Fatalf("missing currency: %v", err)
	}
}

func TestLegacyCacheFormatIsRead(t *testing.T) {
	dir := t.TempDir()
	c := &clock{time.Date(2026, 3, 1, 12, 0, 0, 0, time.Local)}
	legacy := `{"timestamp":` + jsonInt(c.t.Add(-time.Hour).UnixMilli()) + `,"base":"EUR","rates":{"USD":1.2}}`
	if err := os.WriteFile(filepath.Join(dir, CacheFile), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	f := newFake(t)
	f.offline.Store(true)
	table := newService(t, dir, f, c).Latest(context.Background())
	if table == nil || !table.Exact || table.Rates["USD"] != 1.2 {
		t.Fatalf("legacy: %+v", table)
	}
}

func TestTimeoutGivesUp(t *testing.T) {
	f := newFake(t)
	f.delay = 300 * time.Millisecond
	s := New(Options{Dir: t.TempDir(), Timeout: 20 * time.Millisecond, BaseURL: f.srv.URL, Logger: log.New(io.Discard, "", 0)})
	start := time.Now()
	if table := s.Latest(context.Background()); table != nil {
		t.Fatalf("table after a timeout: %+v", table)
	}
	if time.Since(start) > 250*time.Millisecond {
		t.Errorf("did not give up in time: %v", time.Since(start))
	}
	s0 := New(Options{Dir: t.TempDir(), Timeout: 0, BaseURL: f.srv.URL, Logger: log.New(io.Discard, "", 0)})
	if table := s0.Latest(context.Background()); table != nil {
		t.Fatalf("TABUP_RATE_TIMEOUT=0 gives up at once: %+v", table)
	}
}

func jsonInt(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}
