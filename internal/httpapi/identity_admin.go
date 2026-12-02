package httpapi

import (
	"net/http"

	"github.com/Ulzuhan/tabup/internal/apierr"
	"github.com/Ulzuhan/tabup/internal/auth"
	"github.com/Ulzuhan/tabup/internal/oidc"
)

// Password-reset links (src/app/api/auth/reset/route.ts) and the admin API
// (src/app/api/admin/{users,errors}/route.ts). With an identity provider none
// of this exists: accounts are the provider's, there is nothing to approve
// and no password to reset here, so the reset routes answer 404 and nobody is
// an admin (auth.IsAdmin).

// recentErrorsLimit is recentErrors()'s default.
const recentErrorsLimit = 100

// readReset is GET /api/auth/reset: what a link is worth, so the page can say
// something useful before asking anything. No session needed. The address is
// shown so a link forwarded to the wrong person is obvious to them.
func (s *Server) readReset(w http.ResponseWriter, r *http.Request) {
	if s.cfg.OIDCConfigured() {
		fail(w, apierr.NotFound, http.StatusNotFound)
		return
	}
	token, _ := oidc.ParseQuery(r.URL.RawQuery).Get("token")
	info, err := s.auth.ReadPasswordReset(r.Context(), token)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := orderedObject{{"state", string(info.State)}}
	if info.State == auth.ResetOK {
		out = append(out, Field{"email", info.Email}, Field{"name", info.Name})
	}
	writeJSON(w, http.StatusOK, out)
}

// redeemReset is POST /api/auth/reset: sets a new password from a link the
// admin handed out. The token is the credential for this one act: single
// use, an hour long, and it takes every session of the account with it.
// Throttled per address all the same: an endpoint that hashes a password for
// anybody who asks is worth not leaving open to being hammered.
func (s *Server) redeemReset(w http.ResponseWriter, r *http.Request) {
	if s.cfg.OIDCConfigured() {
		fail(w, apierr.NotFound, http.StatusNotFound)
		return
	}
	key := auth.ClientKey(r, "reset")
	if s.auth.TooManyAttempts(key) {
		fail(w, apierr.Throttled, http.StatusTooManyRequests)
		return
	}
	body, ok := jsonBody(r)
	if !ok {
		fail(w, apierr.BadJSON, http.StatusBadRequest)
		return
	}
	password := jsStringOrEmpty(body.Raw("password"))
	if problem := auth.PasswordProblem(password); problem != "" {
		fail(w, problem, http.StatusBadRequest)
		return
	}

	ctx := r.Context()
	state, user, err := s.auth.RedeemPasswordReset(ctx, jsStringOrEmpty(body.Raw("token")), password)
	if err != nil {
		s.logError(r, "POST /api/auth/reset", err)
		fail(w, apierr.SaveFailed, http.StatusInternalServerError)
		return
	}
	if state != auth.ResetOK {
		s.auth.RecordAttempt(key)
		// Not fail(): the code is the token's state (expired | used |
		// unknown), with the same shape fail() produces.
		writeJSON(w, http.StatusBadRequest, orderedObject{{"error", string(state)}, {"code", string(state)}})
		return
	}
	s.auth.ClearAttempts(key)

	// Choosing a password proves holding the link, not having been let in:
	// an account still waiting for approval keeps waiting, without a session.
	if !auth.IsApproved(user) {
		writeJSON(w, http.StatusOK, orderedObject{{"ok", true}, {"pending", true}})
		return
	}
	if err := s.auth.CreateSession(ctx, w, user.ID); err != nil {
		s.logError(r, "POST /api/auth/reset", err)
		fail(w, apierr.SaveFailed, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, orderedObject{{"ok", true}})
}

// requireAdmin re-checks the role on every request rather than trusting the
// interface to hide the page: it is the only thing between an ordinary
// account and approving itself. ok=false means the refusal is written.
func (s *Server) requireAdmin(w http.ResponseWriter, r *http.Request) (*auth.User, bool) {
	user, ok := s.currentUser(w, r)
	if !ok {
		return nil, false
	}
	if !s.auth.IsAdmin(user) {
		fail(w, apierr.NotAllowed, http.StatusForbidden)
		return nil, false
	}
	return user, true
}

// accountsSnapshot is `{pending: pendingUsers(), users: approvedUsers()}`.
type accountsSnapshot struct {
	Pending []auth.PendingUser  `json:"pending"`
	Users   []auth.ApprovedUser `json:"users"`
}

func (s *Server) snapshot(r *http.Request) (*accountsSnapshot, error) {
	pending, err := s.auth.PendingUsers(r.Context())
	if err != nil {
		return nil, err
	}
	approved, err := s.auth.ApprovedUsers(r.Context())
	if err != nil {
		return nil, err
	}
	return &accountsSnapshot{Pending: pending, Users: approved}, nil
}

// adminUsers is GET /api/admin/users.
func (s *Server) adminUsers(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	snap, err := s.snapshot(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

// adminUpdateUser is POST /api/admin/users: {id, action} where action is
// "reset-link", "password" (with password), "reject", or anything else for
// approve.
func (s *Server) adminUpdateUser(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	body, ok := jsonBody(r)
	if !ok {
		fail(w, apierr.BadJSON, http.StatusBadRequest)
		return
	}
	if !jsTruthy(body.Raw("id")) {
		fail(w, apierr.MissingField, http.StatusBadRequest, Field{"field", "id"})
		return
	}
	// The id as SQLite compared it: better-sqlite3 bound whatever JSON
	// value came, and threw (inside the route's try) on the unbindable.
	id, bindErr := sqliteText(body.Raw("id"))
	action, _ := body.String("action")
	ctx := r.Context()

	saveFailed := func(err error) {
		s.logError(r, "POST /api/admin/users", err)
		fail(w, apierr.SaveFailed, http.StatusInternalServerError)
	}
	answerSnapshot := func() {
		snap, err := s.snapshot(r)
		if err != nil {
			saveFailed(err)
			return
		}
		writeJSON(w, http.StatusOK, snap)
	}

	switch action {
	case "reset-link":
		// A link rather than a password read out over the phone: single use,
		// dead within the hour.
		if bindErr != nil {
			saveFailed(bindErr)
			return
		}
		target, err := s.auth.UserByID(ctx, id)
		if err != nil {
			saveFailed(err)
			return
		}
		if target == nil {
			fail(w, apierr.NotFound, http.StatusNotFound)
			return
		}
		token, expiresAt, err := s.auth.CreatePasswordReset(ctx, target.ID)
		if err != nil {
			saveFailed(err)
			return
		}
		writeJSON(w, http.StatusOK, orderedObject{{"token", token}, {"expiresAt", expiresAt}, {"email", target.Email}})

	case "password":
		password := jsStringOrEmpty(body.Raw("password"))
		if problem := auth.PasswordProblem(password); problem != "" {
			fail(w, problem, http.StatusBadRequest)
			return
		}
		if bindErr != nil {
			saveFailed(bindErr)
			return
		}
		done, err := s.auth.SetPassword(ctx, id, password)
		if err != nil {
			saveFailed(err)
			return
		}
		if !done {
			fail(w, apierr.NotFound, http.StatusNotFound)
			return
		}
		answerSnapshot()

	default:
		if bindErr != nil {
			saveFailed(bindErr)
			return
		}
		decide := s.auth.ApproveUser
		if action == "reject" {
			decide = s.auth.RejectUser
		}
		done, err := decide(ctx, id)
		if err != nil {
			saveFailed(err)
			return
		}
		if !done {
			fail(w, apierr.NotFound, http.StatusNotFound)
			return
		}
		answerSnapshot()
	}
}

// adminErrors is GET /api/admin/errors: server failures, most recent first.
func (s *Server) adminErrors(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	s.answerErrors(w, r)
}

// adminUpdateErrors is POST /api/admin/errors. Dismissing keeps the row and
// marks it read, so a failure that comes back is visibly one that came
// back; {"action":"clear"} throws the history away.
func (s *Server) adminUpdateErrors(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	body, ok := jsonBody(r)
	if !ok {
		fail(w, apierr.BadJSON, http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	var err error
	if action, _ := body.String("action"); action == "clear" {
		err = s.errors.Clear(ctx)
	} else {
		// acknowledgeErrors(body.id): `if (id)` one row, else every row. The
		// id was bound as it came (a string or a REAL); anything else threw.
		var id any
		if raw := body.Raw("id"); jsTruthy(raw) {
			switch raw.(type) {
			case string, float64:
				id = raw
			default:
				err = errCannotBind
			}
		}
		if err == nil {
			err = s.errors.Acknowledge(ctx, id)
		}
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.answerErrors(w, r)
}

func (s *Server) answerErrors(w http.ResponseWriter, r *http.Request) {
	list, err := s.errors.Recent(r.Context(), recentErrorsLimit)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, orderedObject{{"errors", list}})
}
