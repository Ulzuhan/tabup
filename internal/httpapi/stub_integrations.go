package httpapi

// Owned by the integrations work: exchange rates (src/lib/rates.ts,
// /api/rates), push (src/lib/push.ts, /api/push), receipt photos
// (src/lib/receipts.ts, /api/trips/{id}/receipt), recurring expenses
// (src/lib/recurring.ts, /api/recurring and its export) and housekeeping
// (src/lib/housekeeping.ts).
//
// Besides the routes (integrations_*.go), this domain provides the Rates,
// Notifier and Receipts implementations of deps.go (NewRates, NewNotifier,
// NewReceipts, wired in cmd/tabup/main.go).

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/Ulzuhan/tabup/internal/config"
	"github.com/Ulzuhan/tabup/internal/housekeeping"
	"github.com/Ulzuhan/tabup/internal/push"
	"github.com/Ulzuhan/tabup/internal/rates"
	"github.com/Ulzuhan/tabup/internal/receipts"
)

// integrationsState is the integrations domain's state on the Server.
type integrationsState struct {
	// rates is the service behind deps.Rates; nil when that is not ours
	// (NoRates), and then /api/rates has no table either.
	rates *rates.Service
	// push stores subscriptions; it is the service behind deps.Notifier when
	// that is ours, so shutdown drains the deliveries it started.
	push *push.Service
	// receipts stores, serves and reads photos.
	receipts *receipts.Store
	// Limit compressed uploads in memory, including those waiting for the decoder.
	uploadSlots chan struct{}
}

// initIntegrations runs once in New, before any route is served.
func (s *Server) initIntegrations() error {
	if r, ok := s.deps.Rates.(*ratesDep); ok {
		s.integrations.rates = r.svc
	}
	if n, ok := s.deps.Notifier.(*notifierDep); ok {
		s.integrations.push = n.svc
	} else {
		s.integrations.push = push.New(s.db, push.Options{Subject: s.cfg.PushSubject, Logger: s.logger})
	}
	s.integrations.uploadSlots = make(chan struct{}, 4)
	s.integrations.receipts = receipts.New(receipts.Options{
		Dir:        s.cfg.ReceiptsDir,
		OllamaURL:  s.cfg.OllamaURL,
		OCRModel:   s.cfg.OCRModel,
		OCRTimeout: s.cfg.OCRTimeout,
		LogError:   s.errors.Record,
	})
	return nil
}

// StartBackground starts the periodic work (startHousekeeping: one sweep at
// start, then every six hours) and returns a channel that is closed once it
// has all stopped after ctx is cancelled. main.go calls it after New and
// waits on it during shutdown, before closing the database.
//
// Push deliveries still in flight at that point are given a moment and then
// cut: a notification nobody got is better than a write to a closed database.
func (s *Server) StartBackground(ctx context.Context) Background {
	done := make(chan struct{})
	sweeper := &housekeeping.Sweeper{
		DB:          s.db,
		ReceiptsDir: s.cfg.ReceiptsDir,
		Logger:      s.logger,
		LogError:    s.errors.Record,
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		sweeper.Run(ctx)
	}()
	go func() {
		wg.Wait()
		s.integrations.push.Drain(500 * time.Millisecond)
		close(done)
	}()
	return done
}

// ─── Implementations of deps.go ─────────────────────────────────────

// ratesDep is Rates on top of src/lib/rates.ts's port.
type ratesDep struct{ svc *rates.Service }

// NewRates is the Rates of the real server: Frankfurter (TABUP_RATES_URL,
// the public API by default), the cache file in TABUP_DATA_DIR,
// TABUP_RATE_TIMEOUT.
func NewRates(cfg config.Config, logger *log.Logger) Rates {
	return &ratesDep{rates.New(rates.Options{
		Dir: cfg.DataDir, Timeout: cfg.RateTimeout, BaseURL: cfg.RatesURL, Logger: logger,
	})}
}

func (d *ratesDep) Convert(ctx context.Context, amount float64, from, to string, on int64) (Conversion, error) {
	c, err := d.svc.Convert(ctx, amount, from, to, on)
	if errors.Is(err, rates.ErrNoRate) {
		return Conversion{}, fmt.Errorf("%w for %s → %s", ErrNoRate, from, to)
	}
	if err != nil {
		return Conversion{}, err
	}
	return Conversion{Amount: c.Amount, RateUsed: c.RateUsed, Rate: c.Rate}, nil
}

// notifierDep is Notifier on top of src/lib/push.ts's port.
type notifierDep struct{ svc *push.Service }

// NewNotifier is the Notifier of the real server: Web Push with the VAPID
// pair kept in app_settings, TABUP_PUSH_SUBJECT.
func NewNotifier(cfg config.Config, sqlDB *sql.DB, logger *log.Logger) Notifier {
	return &notifierDep{push.New(sqlDB, push.Options{Subject: cfg.PushSubject, Logger: logger})}
}

func (d *notifierDep) Notify(userIDs []string, n Notification) {
	d.svc.Notify(userIDs, push.Notification(n))
}

// receiptsDep is Receipts on top of src/lib/receipts.ts's port.
type receiptsDep struct{ store *receipts.Store }

// NewReceipts is the Receipts of the real server: photos under
// TABUP_DATA_DIR/receipts.
func NewReceipts(cfg config.Config) Receipts {
	return &receiptsDep{receipts.New(receipts.Options{Dir: cfg.ReceiptsDir})}
}

func (d *receiptsDep) Delete(ctx context.Context, tripID, filename string) error {
	return d.store.Delete(ctx, tripID, filename)
}
