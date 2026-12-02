package httpapi

// Owned by the integrations work: exchange rates (src/lib/rates.ts,
// /api/rates), push (src/lib/push.ts, /api/push), receipt photos
// (src/lib/receipts.ts, /api/trips/{id}/receipt), recurring expenses
// (src/lib/recurring.ts, /api/recurring and its export) and housekeeping
// (src/lib/housekeeping.ts).
//
// Besides the routes, this domain provides the Rates, Notifier and Receipts
// implementations of deps.go (wired in cmd/tabup/main.go).

import (
	"context"
	"net/http"
)

// integrationsState is the integrations domain's state on the Server.
type integrationsState struct{}

// initIntegrations runs once in New, before any route is served.
func (s *Server) initIntegrations() error { return nil }

// StartBackground starts the periodic work (startHousekeeping: one sweep at
// start, then every six hours) and returns a channel that is closed once it
// has all stopped after ctx is cancelled. main.go calls it after New and
// waits on it during shutdown, before closing the database.
func (s *Server) StartBackground(ctx context.Context) Background {
	_ = ctx
	return closedBackground()
}

// GET /api/rates
func (s *Server) rates(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// GET /api/push
func (s *Server) pushStatus(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// POST /api/push
func (s *Server) pushSubscribe(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// DELETE /api/push
func (s *Server) pushUnsubscribe(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// POST /api/trips/{id}/receipt (needs isSameOriginMutation)
func (s *Server) uploadReceipt(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// GET /api/trips/{id}/receipt
func (s *Server) getReceipt(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// GET /api/recurring
func (s *Server) listRecurring(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// POST /api/recurring
func (s *Server) addRecurring(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// PATCH /api/recurring
func (s *Server) updateRecurring(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// DELETE /api/recurring
func (s *Server) deleteRecurring(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// GET /api/recurring/export
func (s *Server) exportRecurring(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }
