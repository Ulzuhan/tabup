// Package httpapi is the HTTP side of TabUp: the router, the middleware, the
// API routes and the pages, behaving over HTTP exactly as the Next.js server
// did (routes, status codes, JSON bodies, cookies, headers).
//
// File ownership while the port is split between people working in parallel
// is in docs/GO-PORT.md. In short: server.go, middleware.go, respond.go,
// origin.go, authorize.go, deps.go, health.go and auth_routes.go are the
// core; each stub_*.go file belongs to one domain, which replaces the stubs in
// it (and may add files of its own).
package httpapi

import (
	"database/sql"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Ulzuhan/tabup/internal/auth"
	"github.com/Ulzuhan/tabup/internal/config"
	"github.com/Ulzuhan/tabup/internal/errlog"
)

// Options is everything New needs.
type Options struct {
	Config config.Config
	DB     *sql.DB
	Auth   *auth.Service
	Errors *errlog.Log
	Deps   Deps
	// Logger defaults to a logger on stderr.
	Logger *log.Logger
}

// Server is the whole HTTP surface.
type Server struct {
	cfg    config.Config
	db     *sql.DB
	auth   *auth.Service
	errors *errlog.Log
	deps   Deps
	logger *log.Logger
	mux    *http.ServeMux

	// Per-domain state. Each type is declared in that domain's stub file,
	// so a domain can add what it needs without editing this one.
	trips        tripsState
	integrations integrationsState
	identity     identityState
	pages        pagesState

	// Requests being served, so shutdown can wait for them before the
	// database closes under a handler that is still writing.
	inFlight atomic.Int64
}

// New builds the server and registers every route.
func New(o Options) (*Server, error) {
	if o.Logger == nil {
		o.Logger = log.New(os.Stderr, "", log.LstdFlags)
	}
	if o.Errors == nil {
		o.Errors = errlog.New(o.DB, o.Logger)
	}
	s := &Server{
		cfg:    o.Config,
		db:     o.DB,
		auth:   o.Auth,
		errors: o.Errors,
		deps:   o.Deps.withDefaults(),
		logger: o.Logger,
	}
	for _, initDomain := range []func() error{s.initTrips, s.initIntegrations, s.initIdentity, s.initPages} {
		if err := initDomain(); err != nil {
			return nil, err
		}
	}
	s.routes()
	return s, nil
}

// methods maps an HTTP method to its handler for one path.
type methods map[string]http.HandlerFunc

// routes registers every path the Node server answered. One line per route
// file of src/app (plus the pages), with the methods that file exported.
func (s *Server) routes() {
	m := http.NewServeMux()
	s.mux = m
	h := func(pattern string, ms methods) { m.Handle(pattern, dispatch(ms)) }

	// ── Core: health and accounts (auth_routes.go, health.go) ──────────────
	h("/healthz", methods{"GET": s.healthz})
	h("/api/auth/login", methods{"POST": s.login})
	h("/api/auth/register", methods{"POST": s.register})
	h("/api/auth/logout", methods{"POST": s.logout})
	h("/api/auth/me", methods{"GET": s.me, "PATCH": s.updateMe, "DELETE": s.deleteMe})

	// ── Trips (stub_trips.go) ──────────────────────────────────────────────
	h("/api/groups", methods{"GET": s.groups})
	h("/api/trips/{id}/preferences", methods{"PATCH": s.groupPreferences})
	h("/api/trips", methods{"GET": s.listTrips, "POST": s.createTrip})
	h("/api/trips/{id}", methods{"GET": s.getTrip, "PATCH": s.updateTrip, "DELETE": s.deleteTrip})
	h("/api/trips/{id}/expense", methods{"POST": s.addExpense, "PATCH": s.updateExpense, "DELETE": s.deleteExpense})
	h("/api/trips/{id}/payment", methods{"POST": s.addPayment, "DELETE": s.deletePayment})
	h("/api/trips/{id}/comment", methods{"GET": s.listComments, "POST": s.addComment, "DELETE": s.deleteComment})
	h("/api/trips/{id}/claim", methods{"GET": s.claimCandidates, "POST": s.claimMember})
	h("/api/trips/{id}/activity", methods{"GET": s.tripActivity})
	h("/api/trips/{id}/pay-to", methods{"GET": s.tripPayTo})
	h("/api/trips/{id}/invite", methods{"POST": s.createInvite})
	h("/api/trips/{id}/export", methods{"GET": s.exportTrip})
	h("/api/join", methods{"POST": s.joinTrip})
	h("/api/account/export", methods{"GET": s.exportAccount})

	// ── Integrations (stub_integrations.go) ────────────────────────────────
	if s.cfg.TripPanelOrigin != "" && s.cfg.OIDC != nil && len(s.cfg.TripPanelKey) >= 32 {
		h("/api/trippanel", methods{"OPTIONS": s.tripPanel, "POST": s.tripPanel})
	}
	h("/api/rates", methods{"GET": s.rates})
	h("/api/push", methods{"GET": s.pushStatus, "POST": s.pushSubscribe, "DELETE": s.pushUnsubscribe})
	h("/api/trips/{id}/receipt", methods{"POST": s.uploadReceipt, "GET": s.getReceipt})
	h("/api/recurring", methods{"GET": s.listRecurring, "POST": s.addRecurring,
		"PATCH": s.updateRecurring, "DELETE": s.deleteRecurring})
	h("/api/recurring/{id}/pause", methods{"PATCH": s.pauseRecurring})
	h("/api/recurring/export", methods{"GET": s.exportRecurring})

	// ── Identity (stub_identity.go) ────────────────────────────────────────
	h("/api/auth/oidc", methods{"GET": s.oidcStart})
	h("/api/auth/callback", methods{"GET": s.oidcCallback})
	h("/api/auth/backchannel-logout", methods{"POST": s.backchannelLogout})
	h("/api/auth/reset", methods{"GET": s.readReset, "POST": s.redeemReset})
	h("/api/admin/users", methods{"GET": s.adminUsers, "POST": s.adminUpdateUser})
	h("/api/admin/errors", methods{"GET": s.adminErrors, "POST": s.adminUpdateErrors})

	// ── Anything else under /api: src/app/api/[...slug]/route.ts ───────────
	h("/api/", methods{"GET": s.apiNotFound, "POST": s.apiNotFound, "PUT": s.apiNotFound,
		"PATCH": s.apiNotFound, "DELETE": s.apiNotFound, "HEAD": s.apiNotFound})
	// `[...slug]` needs at least one segment: /api itself is the HTML 404, and
	// registering it stops ServeMux from redirecting /api to /api/.
	m.HandleFunc("/api", s.staticOrNotFound)

	// ── Pages and static files (stub_pages.go) ─────────────────────────────
	page := func(fn http.HandlerFunc) methods { return methods{"GET": fn, "POST": fn} }
	h("/{$}", page(s.pageHome))
	h("/login", page(s.pageLogin))
	h("/settings", page(s.pageSettings))
	h("/admin", page(s.pageAdmin))
	h("/recurring", page(s.pageRecurring))
	h("/trip/{id}", page(s.pageTrip))
	h("/trip/{id}/print", page(s.pageTripPrint))
	h("/join/{token}", page(s.pageJoin))
	h("/reset/{token}", page(s.pageReset))
	h("/robots.txt", methods{"GET": s.robotsTxt})
	h("/sitemap.xml", methods{"GET": s.sitemapXML})
	h("/manifest.webmanifest", methods{"GET": s.manifest})
	// Everything else: a file of the build or of public/, or the not-found
	// page. There is no SPA fallback: an unknown path is a 404.
	m.HandleFunc("/", s.staticOrNotFound)
}

// dispatch answers one path the way a Next route file does: the exported
// method runs, HEAD falls back to GET, OPTIONS lists what is allowed (204,
// `Allow` sorted, with HEAD and OPTIONS), and any other method is a bare 405.
func dispatch(ms methods) http.Handler {
	allowed := map[string]bool{"OPTIONS": true}
	for method := range ms {
		allowed[method] = true
		if method == "GET" {
			allowed["HEAD"] = true
		}
	}
	list := make([]string, 0, len(allowed))
	for method := range allowed {
		list = append(list, method)
	}
	slices.Sort(list)
	allow := strings.Join(list, ", ")

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fn, ok := ms[r.Method]; ok {
			fn(w, r)
			return
		}
		if r.Method == http.MethodHead {
			if fn, ok := ms["GET"]; ok {
				fn(w, r)
				return
			}
		}
		if r.Method == http.MethodOptions {
			w.Header().Set("Allow", allow)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusMethodNotAllowed)
	})
}

// ServeHTTP counts the request in flight, recovers a panicking handler into
// an empty 500 (what Next sent for an uncaught exception), and runs the
// middleware chain.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.inFlight.Add(1)
	defer s.inFlight.Add(-1)
	defer func() {
		if rec := recover(); rec != nil {
			if rec == http.ErrAbortHandler {
				panic(rec)
			}
			s.logger.Printf("[tabup] panic in %s %s: %v", r.Method, r.URL.Path, rec)
			w.WriteHeader(http.StatusInternalServerError)
		}
	}()
	s.serve(w, r)
}

// InFlight is how many requests are being served right now.
func (s *Server) InFlight() int64 { return s.inFlight.Load() }

// WaitIdle waits until no request is in flight, or until timeout. It reports
// whether the server went idle. Wall-clock on purpose: it is a real wait.
func (s *Server) WaitIdle(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if s.inFlight.Load() == 0 {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Background is what StartBackground returns: a channel closed once every
// background task has stopped after ctx is cancelled.
type Background <-chan struct{}

// closedBackground is a Background with nothing running.
func closedBackground() Background {
	ch := make(chan struct{})
	close(ch)
	return ch
}
