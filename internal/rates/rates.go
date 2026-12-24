// Package rates is src/lib/rates.ts: exchange rates, and the one rule that
// matters, never invent one.
//
// Rates come from Frankfurter (the European Central Bank's daily reference
// rates, quoted against the euro). A past day is fetched once and kept for
// good in the same file Node used, TABUP_DATA_DIR/.exchange-rates-cache.json,
// in the same format. Today's table is refetched when it is older than an
// hour, which is what Next's `fetch(..., { next: { revalidate: 3600 } })`
// did without saying so; when Frankfurter cannot be reached, the last table
// on disk stands in, marked as not exact once it is a day old.
package rates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/Ulzuhan/tabup/internal/jsval"
)

// ErrNoRate is convertTo() throwing: no table at all, or a currency missing
// from it.
var ErrNoRate = errors.New("no exchange rate available")

// CacheFile is the name of the cache inside the data directory.
const CacheFile = ".exchange-rates-cache.json"

const (
	// staleAfter is how long a cached "latest" may stand in, when
	// Frankfurter cannot be reached, before it is called approximate.
	staleAfter = 24 * time.Hour
	// freshFor is how long a fetched "latest" is served without asking
	// again: Next's `revalidate: 3600`.
	freshFor = time.Hour
	// maxTime is the largest |ms| a JavaScript Date holds.
	maxTime = 8.64e15
)

// Table is RateTable: the euro-based rates for a day.
type Table struct {
	Rates map[string]float64
	// Exact is false when these are not the rates that were asked for: a
	// stale cache, or today's standing in for a day that could not be
	// fetched.
	Exact bool
	// FetchedAt is when the table was fetched (ms), 0 for a kept past day.
	FetchedAt int64
}

// Conversion is Conversion of src/lib/rates.ts.
type Conversion struct {
	Amount   float64
	RateUsed bool
	Rate     float64 // source units per one unit of the group currency
}

// Options configures a Service.
type Options struct {
	// Dir is TABUP_DATA_DIR (resolved), where the cache file lives.
	Dir string
	// Timeout is TABUP_RATE_TIMEOUT. Zero gives up at once, as
	// AbortSignal.timeout(0) did.
	Timeout time.Duration
	// BaseURL defaults to https://api.frankfurter.dev/v1.
	BaseURL string
	// Client defaults to a plain http.Client.
	Client *http.Client
	// Now defaults to time.Now.
	Now func() time.Time
	// Logger receives cache write failures (log.Default() when nil).
	Logger *log.Logger
}

// Service fetches, caches and converts.
type Service struct {
	file    string
	dir     string
	timeout time.Duration
	baseURL string
	client  *http.Client
	now     func() time.Time
	logger  *log.Logger

	// fileMu serialises read-modify-write of the cache file: two
	// conversions of different past days must not lose each other's entry.
	fileMu sync.Mutex

	memMu sync.Mutex
	mem   *latest // the last table fetched from the network
}

// New returns a Service.
func New(o Options) *Service {
	if o.BaseURL == "" {
		o.BaseURL = "https://api.frankfurter.dev/v1"
	}
	if o.Client == nil {
		o.Client = &http.Client{}
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = log.Default()
	}
	return &Service{
		file:    filepath.Join(o.Dir, CacheFile),
		dir:     o.Dir,
		timeout: o.Timeout,
		baseURL: o.BaseURL,
		client:  o.Client,
		now:     o.Now,
		logger:  o.Logger,
	}
}

// ─── The cache file ─────────────────────────────────────────────────

type latest struct {
	FetchedAt int64              `json:"fetchedAt"`
	Rates     map[string]float64 `json:"rates"`
}

// cacheFile is RateCache.
type cacheFile struct {
	Latest     *latest                       `json:"latest,omitempty"`
	Historical map[string]map[string]float64 `json:"historical"`
}

// readCache is readCache(): an unreadable file is an empty cache, and the
// old single-table format `{timestamp, base, rates}` is read as "latest".
func (s *Service) readCache() cacheFile {
	empty := cacheFile{Historical: map[string]map[string]float64{}}
	raw, err := os.ReadFile(s.file)
	if err != nil {
		return empty
	}
	var parsed struct {
		Latest     *latest                       `json:"latest"`
		Historical map[string]map[string]float64 `json:"historical"`
		Timestamp  *float64                      `json:"timestamp"`
		Rates      map[string]float64            `json:"rates"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return empty
	}
	if parsed.Rates != nil && parsed.Latest == nil {
		var ts int64
		if parsed.Timestamp != nil {
			ts = int64(*parsed.Timestamp)
		}
		return cacheFile{Latest: &latest{FetchedAt: ts, Rates: parsed.Rates}, Historical: empty.Historical}
	}
	out := cacheFile{Latest: parsed.Latest, Historical: parsed.Historical}
	if out.Latest != nil && out.Latest.Rates == nil {
		out.Latest = nil
	}
	if out.Historical == nil {
		out.Historical = empty.Historical
	}
	return out
}

// writeCache is writeCache(): `JSON.stringify(cache, null, 2)`. A cache that
// cannot be written is slower, not broken. Written to a temporary file and
// renamed, so a crash never leaves half a file behind.
func (s *Service) writeCache(c cacheFile) {
	data, err := json.MarshalIndent(c, "", "  ")
	if err == nil {
		err = os.MkdirAll(s.dir, 0o755)
	}
	if err == nil {
		tmp := s.file + ".tmp"
		if err = os.WriteFile(tmp, data, 0o644); err == nil {
			err = os.Rename(tmp, s.file)
		}
	}
	if err != nil {
		s.logger.Printf("Could not write the exchange-rate cache: %v", err)
	}
}

// ─── Tables ─────────────────────────────────────────────────────────

// ISODay is isoDay(): the local calendar day of ms.
func ISODay(ms int64) string { return jsval.LocalISODay(ms) }

// Latest is fetchExchangeRates(): today's table, or nil when there is none
// at all (never fetched and nothing on disk).
func (s *Service) Latest(ctx context.Context) *Table { return s.ratesFor(ctx, "") }

// TableFor is ratesFor(day): the table for an ISO day, or for today when day
// is "" or not in the past. Nil when there is no table at all.
func (s *Service) TableFor(ctx context.Context, day string) *Table { return s.ratesFor(ctx, day) }

func (s *Service) ratesFor(ctx context.Context, day string) *Table {
	now := s.now()
	today := jsval.LocalISODay(now.UnixMilli())
	if day != "" && day < today {
		s.fileMu.Lock()
		kept := s.readCache().Historical[day]
		s.fileMu.Unlock()
		if kept != nil {
			return &Table{Rates: kept, Exact: true}
		}
		if fetched := s.fetchTable(ctx, day); fetched != nil {
			s.fileMu.Lock()
			c := s.readCache()
			c.Historical[day] = fetched
			s.writeCache(c)
			s.fileMu.Unlock()
			return &Table{Rates: fetched, Exact: true, FetchedAt: s.now().UnixMilli()}
		}
		// Today's rate is better than refusing to record the expense, but
		// it is not the rate that applied, so say so.
		fallback := s.ratesFor(ctx, "")
		if fallback == nil {
			return nil
		}
		fallback.Exact = false
		return fallback
	}

	s.memMu.Lock()
	mem := s.mem
	s.memMu.Unlock()
	if mem != nil && now.UnixMilli()-mem.FetchedAt < freshFor.Milliseconds() && now.UnixMilli() >= mem.FetchedAt {
		return &Table{Rates: mem.Rates, Exact: true, FetchedAt: mem.FetchedAt}
	}

	if fetched := s.fetchTable(ctx, "latest"); fetched != nil {
		fetchedAt := s.now().UnixMilli()
		entry := &latest{FetchedAt: fetchedAt, Rates: fetched}
		s.memMu.Lock()
		s.mem = entry
		s.memMu.Unlock()
		s.fileMu.Lock()
		c := s.readCache()
		c.Latest = entry
		s.writeCache(c)
		s.fileMu.Unlock()
		return &Table{Rates: fetched, Exact: true, FetchedAt: fetchedAt}
	}

	s.fileMu.Lock()
	stored := s.readCache().Latest
	s.fileMu.Unlock()
	// The table in memory is never older than the one on disk unless the
	// disk could not be written; take whichever is newer.
	if mem != nil && (stored == nil || mem.FetchedAt > stored.FetchedAt) {
		stored = mem
	}
	if stored == nil {
		return nil
	}
	return &Table{
		Rates:     stored.Rates,
		Exact:     s.now().UnixMilli()-stored.FetchedAt < staleAfter.Milliseconds(),
		FetchedAt: stored.FetchedAt,
	}
}

// fetchTable is fetchTable(day): nil on any failure, including the timeout.
func (s *Service) fetchTable(ctx context.Context, day string) map[string]float64 {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.baseURL+"/"+day+"?from=EUR", nil)
	if err != nil {
		return nil
	}
	res, err := s.client.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return nil
	}
	var data struct {
		Base  string             `json:"base"`
		Rates map[string]float64 `json:"rates"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&data); err != nil || (data.Base != "" && data.Base != "EUR") || len(data.Rates) == 0 {
		return nil
	}
	for _, n := range data.Rates {
		if !validRate(n) {
			return nil
		}
	}
	return data.Rates
}

// ─── Conversion ─────────────────────────────────────────────────────

// Convert is convertTo(amount, from, to, on). on is when the money was spent
// (ms); 0 means now. The result is rounded to cents. Errors wrap ErrNoRate.
func (s *Service) Convert(ctx context.Context, amount float64, from, to string, on int64) (Conversion, error) {
	if from == to {
		return Conversion{Amount: roundCents(amount), RateUsed: true}, nil
	}
	day := ""
	if on != 0 {
		if math.Abs(float64(on)) > maxTime {
			// new Date(on).toISOString() throws.
			return Conversion{}, fmt.Errorf("%w: invalid date %d", ErrNoRate, on)
		}
		day = ISODay(on)
	}
	table := s.ratesFor(ctx, day)
	if table == nil {
		return Conversion{}, fmt.Errorf("%w for %s → %s", ErrNoRate, from, to)
	}
	rate := func(code string) float64 {
		if code == "EUR" {
			return 1
		}
		return table.Rates[code]
	}
	f, t := rate(from), rate(to)
	if !validRate(f) || !validRate(t) || !validRate(f/t) {
		return Conversion{}, fmt.Errorf("%w for %s → %s", ErrNoRate, from, to)
	}
	return Conversion{Amount: convertCents(amount, f, t), RateUsed: table.Exact, Rate: f / t}, nil
}

func validRate(n float64) bool { return n > 0 && !math.IsInf(n, 0) && !math.IsNaN(n) }

// Use the decimal values as exchanged with the client and the rate provider.
// Round only the final quotient. 0.82 GBP at 0.80 GBP/EUR is 102.5 cents,
// even on machines where float64(0.82 / 0.80) is just below 1.025.
func convertCents(amount, from, to float64) float64 {
	if math.IsInf(amount, 0) || math.IsNaN(amount) {
		return amount
	}
	decimal := func(n float64) *big.Rat {
		r, _ := new(big.Rat).SetString(strconv.FormatFloat(n, 'f', -1, 64))
		return r
	}
	v := decimal(amount)
	v.Mul(v, decimal(to)).Quo(v, decimal(from)).Mul(v, big.NewRat(100, 1)).Add(v, big.NewRat(1, 2))
	cents := new(big.Int).Div(v.Num(), v.Denom())
	result, _ := cents.Float64()
	return result/100 + 0
}

// AtRecordedRate reuses the rate stored with a payment rather than a new
// market price. The caller has already checked the recorded rate is positive.
func AtRecordedRate(amount, rate float64) float64 {
	if !validRate(rate) {
		return 0
	}
	return convertCents(amount, rate, 1)
}

// RoundAmount supports existing API clients that send fractions of a cent.
func RoundAmount(amount float64) float64 { return convertCents(amount, 1, 1) }
func roundCents(n float64) float64       { return RoundAmount(n) }
