package httpapi

// Owned by the identity work: the OIDC flow (src/lib/oidc.ts,
// /api/auth/oidc, /api/auth/callback), back-channel logout
// (src/lib/backchannel.ts), password-reset links (/api/auth/reset) and the
// admin API (/api/admin/users, /api/admin/errors).
//
// The account logic these need is already in internal/auth (approvals.go,
// reset.go, identity.go: PendingUsers, ApproveUser, RejectUser,
// ApprovedUsers, SetPassword, CreatePasswordReset, ReadPasswordReset,
// RedeemPasswordReset, LinkOrCreateFromIdentity) and the error log in
// internal/errlog (Recent, Acknowledge, Clear). The OIDC settings are parsed
// in config.Config.OIDC.
//
// This domain also provides the SessionEnder of deps.go (wired in
// cmd/tabup/main.go), which POST /api/auth/logout uses.

import "net/http"

// identityState is the identity domain's state on the Server.
type identityState struct{}

// initIdentity runs once in New, before any route is served.
func (s *Server) initIdentity() error { return nil }

// GET /api/auth/oidc
func (s *Server) oidcStart(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// GET /api/auth/callback
func (s *Server) oidcCallback(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// POST /api/auth/backchannel-logout
func (s *Server) backchannelLogout(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// GET /api/auth/reset
func (s *Server) readReset(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// POST /api/auth/reset
func (s *Server) redeemReset(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// GET /api/admin/users
func (s *Server) adminUsers(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// POST /api/admin/users
func (s *Server) adminUpdateUser(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// GET /api/admin/errors
func (s *Server) adminErrors(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// POST /api/admin/errors
func (s *Server) adminUpdateErrors(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }
