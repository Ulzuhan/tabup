package httpapi

// Owned by the trips work: src/app/api/trips/**, /api/join,
// /api/account/export and DELETE /api/auth/me, over src/lib/store.ts
// (ported into internal/store, next to the core's access.go).
//
// Replace each stub with the real handler. Keep the method names: server.go
// routes to them. Helpers you need go in this file or in new files of your
// own; ask for core changes rather than editing core files.

import "net/http"

// tripsState is the trips domain's state on the Server.
type tripsState struct{}

// initTrips runs once in New, before any route is served.
func (s *Server) initTrips() error { return nil }

// GET /api/trips
func (s *Server) listTrips(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// POST /api/trips
func (s *Server) createTrip(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// GET /api/trips/{id}
func (s *Server) getTrip(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// PATCH /api/trips/{id}
func (s *Server) updateTrip(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// DELETE /api/trips/{id} (needs isSameOriginMutation)
func (s *Server) deleteTrip(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// POST /api/trips/{id}/expense
func (s *Server) addExpense(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// PATCH /api/trips/{id}/expense
func (s *Server) updateExpense(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// DELETE /api/trips/{id}/expense
func (s *Server) deleteExpense(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// POST /api/trips/{id}/payment
func (s *Server) addPayment(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// DELETE /api/trips/{id}/payment
func (s *Server) deletePayment(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// GET /api/trips/{id}/comment
func (s *Server) listComments(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// POST /api/trips/{id}/comment
func (s *Server) addComment(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// DELETE /api/trips/{id}/comment
func (s *Server) deleteComment(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// GET /api/trips/{id}/claim
func (s *Server) claimCandidates(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// POST /api/trips/{id}/claim
func (s *Server) claimMember(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// GET /api/trips/{id}/activity
func (s *Server) tripActivity(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// GET /api/trips/{id}/pay-to
func (s *Server) tripPayTo(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// POST /api/trips/{id}/invite (needs isSameOriginMutation)
func (s *Server) createInvite(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// GET /api/trips/{id}/export
func (s *Server) exportTrip(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// POST /api/join
func (s *Server) joinTrip(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// GET /api/account/export
func (s *Server) exportAccount(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// DELETE /api/auth/me (closing your own account: deleteAccount in store.ts)
func (s *Server) deleteMe(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }
