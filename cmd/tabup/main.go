// Command tabup is the whole TabUp server: API, pages and assets in one
// binary, replacing the Next.js (Node) server. Node stays to build the
// interface and run the test suites, not to serve.
//
//	tabup                                    serve (HOSTNAME:PORT, default 0.0.0.0:3457)
//	tabup health                             ask the local server's /healthz; exit 0 only on 200
//	tabup backup-db [destination-directory]  verified, compressed snapshot (internal/operator)
//	tabup reset-password --list | <email> [new-password]
//	                                         set an account's password from this machine
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Ulzuhan/tabup/internal/auth"
	"github.com/Ulzuhan/tabup/internal/config"
	"github.com/Ulzuhan/tabup/internal/db"
	"github.com/Ulzuhan/tabup/internal/errlog"
	"github.com/Ulzuhan/tabup/internal/httpapi"
	"github.com/Ulzuhan/tabup/internal/jsstr"
	"github.com/Ulzuhan/tabup/internal/operator"
	"github.com/Ulzuhan/tabup/internal/sessioncheck"
)

func main() {
	log.SetFlags(0)
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "health":
			if err := health(); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		case "backup-db":
			if err := backupDB(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		case "reset-password":
			if err := resetPassword(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		default:
			fmt.Fprintln(os.Stderr, "usage: tabup [health | backup-db [destination-directory] | reset-password [--list | <email> [new-password]]]")
			os.Exit(2)
		}
	}
	if err := serve(); err != nil {
		log.Fatalf("[tabup] %v", err)
	}
}

// ─── Serving ────────────────────────────────────────────────────────

func serve() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	sqlDB, err := db.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	// Migrations belong to a server that is starting up, as in Node: the
	// same statements, the same repairs, before the first request.
	if err := db.Migrate(context.Background(), sqlDB, log.Printf); err != nil {
		sqlDB.Close()
		return fmt.Errorf("migrate %s: %w", cfg.DBPath, err)
	}

	logger := log.New(os.Stderr, "", 0)
	checks, err := sessioncheck.FromEnv("TABUP")
	if err != nil || (checks != nil && !cfg.OIDCConfigured()) {
		sqlDB.Close()
		return sessioncheck.ErrUnavailable
	}
	accounts := auth.New(sqlDB, auth.Options{
		SessionCheck:   checks,
		SessionTTL:     cfg.SessionTTL,
		SecureCookies:  cfg.Production,
		Registration:   cfg.Registration,
		OIDCConfigured: cfg.OIDCConfigured(),
	})

	// Cross-domain dependencies. Each domain replaces its own line with the
	// real implementation; until then these are the no-op defaults of
	// internal/httpapi/deps.go.
	deps := httpapi.Deps{
		// trips: invitation tokens (store.readInvite / redeemInvite)
		Invites: httpapi.NewInvites(sqlDB),

		// integrations: exchange rates (rates.convertTo)
		Rates: httpapi.NewRates(cfg, logger),

		// integrations: push notifications (push.notify)
		Notifier: httpapi.NewNotifier(cfg, sqlDB, logger),

		// integrations: receipt photos (receipts.deleteReceipt)
		Receipts: httpapi.NewReceipts(cfg),

		// identity: the provider's end-session URL (oidc.endSessionUrl)
		SessionEnder: httpapi.NewSessionEnder(cfg),
	}

	api, err := httpapi.New(httpapi.Options{
		Config: cfg,
		DB:     sqlDB,
		Auth:   accounts,
		Errors: errlog.New(sqlDB, logger),
		Deps:   deps,
		Logger: logger,
	})
	if err != nil {
		sqlDB.Close()
		return err
	}

	// Handlers run under this context; cancelling it is how shutdown stops
	// work that would otherwise outlive the grace period.
	base, cancelBase := context.WithCancel(context.Background())
	defer cancelBase()

	srv := &http.Server{
		Addr:    cfg.Addr,
		Handler: api,
		// Node's defaults: 60 s for the headers, 5 min for the whole request.
		// No WriteTimeout: a global one cuts long responses in half.
		ReadHeaderTimeout: time.Minute,
		ReadTimeout:       5 * time.Minute,
		IdleTimeout:       2 * time.Minute,
		BaseContext:       func(net.Listener) context.Context { return base },
		ErrorLog:          log.New(os.Stderr, "[tabup http] ", 0),
	}

	listener, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		sqlDB.Close()
		return err
	}

	tasks, stopTasks := context.WithCancel(context.Background())
	background := api.StartBackground(tasks)

	log.Printf("[tabup] listening on %s · database %s", srv.Addr, cfg.DBPath)
	served := make(chan error, 1)
	go func() {
		if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			served <- err
			return
		}
		served <- nil
	}()

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	select {
	case err := <-served:
		stopTasks()
		<-background
		sqlDB.Close()
		return err
	case sig := <-signals:
		log.Printf("[tabup] %s: no longer accepting requests", sig)
	}

	shutdown(srv, api, cancelBase, stopTasks, background, sqlDB.Close, budgetFromEnv())
	return nil
}

// Budget splits the time allowed to stop. Everything fits INSIDE the total:
// the container gives 10 s before SIGKILL.
type Budget struct {
	Total    time.Duration
	Grace    time.Duration // for requests to finish by themselves
	Handlers time.Duration // for handlers to notice their cancelled context
	Tasks    time.Duration // for background work to stop
}

// budgetFromEnv reads TABUP_SHUTDOWN_MS (default 8000, 200..30000).
func budgetFromEnv() Budget {
	total := 8 * time.Second
	if raw := strings.TrimSpace(os.Getenv("TABUP_SHUTDOWN_MS")); raw != "" {
		if n := jsstr.Number(raw); jsstr.IsFinite(n) {
			total = min(30*time.Second, max(200*time.Millisecond, time.Duration(n)*time.Millisecond))
		}
	}
	return Budget{Total: total, Grace: total / 2, Handlers: total / 4, Tasks: total / 8}
}

// inFlight is what shutdown needs from the server (*httpapi.Server).
type inFlight interface {
	InFlight() int64
	WaitIdle(timeout time.Duration) bool
}

// shutdown stops in order: stop accepting and let in-flight requests finish;
// if they will not, cancel them and wait for the handlers; if even that does
// not do it, cut the connections. Then the background tasks, and only then
// the database, so that nothing writes to a closed handle.
func shutdown(srv *http.Server, api inFlight, cancelBase, stopTasks context.CancelFunc,
	background httpapi.Background, closeDB func() error, b Budget) {

	deadline := time.Now().Add(b.Total)
	left := func() time.Duration { return max(0, time.Until(deadline)) }

	ctx, cancel := context.WithTimeout(context.Background(), min(b.Grace, left()))
	err := srv.Shutdown(ctx)
	cancel()
	if err != nil {
		log.Printf("[tabup] %d request(s) still running; cancelling them", api.InFlight())
		cancelBase()
		if !api.WaitIdle(min(b.Handlers, left())) {
			_ = srv.Close()
			if !api.WaitIdle(left()) {
				log.Printf("[tabup] WARNING: %d handler(s) did not finish in time; closing the database anyway",
					api.InFlight())
			}
		}
	}

	stopTasks()
	select {
	case <-background:
	case <-time.After(min(b.Tasks, left())):
		log.Println("[tabup] WARNING: background work did not stop in time")
	}

	if err := closeDB(); err != nil {
		log.Printf("[tabup] closing the database: %v", err)
	}
	log.Println("[tabup] stopped")
}

// ─── Subcommands ────────────────────────────────────────────────────

// health is the container's health check: GET /healthz on the local port,
// healthy only on 200, redirects not followed (as the Node check did).
func health() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	client := &http.Client{
		Timeout: 4 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	res, err := client.Get("http://127.0.0.1:" + cfg.Port + "/healthz")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz: %d", res.StatusCode)
	}
	return nil
}

// backupDB is `tabup backup-db`, which replaced scripts/backup-db.mjs.
func backupDB(args []string) error {
	operator.PrivateFiles()
	backup, err := operator.BackupFromEnv(args, os.LookupEnv)
	if err != nil {
		return err
	}
	backup.Out, backup.Err = os.Stdout, os.Stderr
	return backup.Run(context.Background())
}

// resetPassword is `tabup reset-password`, which replaced
// scripts/reset-password.mjs.
func resetPassword(args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	reset := operator.ResetPassword{DBPath: cfg.DBPath, Out: os.Stdout}
	return reset.Run(context.Background(), args)
}
