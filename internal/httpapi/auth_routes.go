package httpapi

import (
	"net/http"
	"strings"

	"github.com/Ulzuhan/tabup/internal/apierr"
	"github.com/Ulzuhan/tabup/internal/auth"
	"github.com/Ulzuhan/tabup/internal/config"
	"github.com/Ulzuhan/tabup/internal/jsstr"
	"github.com/Ulzuhan/tabup/internal/store"
)

// signedIn is the `{user, tripId}` answer of login and register.
type signedIn struct {
	User   auth.PublicUser `json:"user"`
	TripID *string         `json:"tripId"`
}

// redeem spends an invitation for a freshly signed-in account and returns the
// trip it joined, or nil.
func (s *Server) redeem(r *http.Request, token string, user *auth.User) (*string, error) {
	joined, err := s.deps.Invites.Redeem(r.Context(), token, user)
	if err != nil || joined == nil {
		return nil, err
	}
	id := joined.TripID
	return &id, nil
}

// login is POST /api/auth/login (src/app/api/auth/login/route.ts).
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	// With a provider, a local password must not get around its MFA.
	if s.cfg.OIDCConfigured() {
		fail(w, apierr.NotFound, http.StatusNotFound)
		return
	}
	body, ok := jsonBody(r)
	if !ok {
		fail(w, apierr.BadJSON, http.StatusBadRequest)
		return
	}
	email, _ := body.String("email")
	password, _ := body.String("password")

	// Throttled per address and per account. Per address only when there is
	// one: everybody the server cannot tell apart would share the counter,
	// and ten failures of anyone would lock the whole instance out.
	ipKey := ""
	if addr := auth.ClientAddress(r); addr != "" {
		ipKey = addr + ":login"
	}
	accountKey := "account:" + jsstr.Lower(email)
	if (ipKey != "" && s.auth.TooManyAttempts(ipKey)) || s.auth.TooManyAttempts(accountKey) {
		fail(w, apierr.Throttled, http.StatusTooManyRequests)
		return
	}
	if ipKey != "" {
		s.auth.RecordAttempt(ipKey)
	}
	s.auth.RecordAttempt(accountKey)

	user, err := s.auth.Authenticate(r.Context(), email, password)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if user == nil {
		// One message for both cases: which half was wrong is not the
		// caller's business.
		fail(w, apierr.WrongCredentials, http.StatusUnauthorized)
		return
	}
	// Told apart from a wrong password on purpose.
	if user.ApprovedAt == nil {
		fail(w, apierr.PendingApproval, http.StatusForbidden)
		return
	}

	// Both counters: a correct sign-in must not leave the shared one climbing.
	s.auth.ClearAttempts(accountKey)
	if ipKey != "" {
		s.auth.ClearAttempts(ipKey)
	}

	if err := s.auth.CreateSession(r.Context(), w, user.ID); err != nil {
		s.internalError(w, r, err)
		return
	}

	var tripID *string
	if token, isString := body.String("inviteToken"); isString {
		if tripID, err = s.redeem(r, token, user); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, signedIn{User: user.Public(), TripID: tripID})
}

// register is POST /api/auth/register: creates an account. A valid
// invitation token is both permission to register on a closed instance and
// the trip the new account joins on the way in.
func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	if s.cfg.OIDCConfigured() {
		fail(w, apierr.NotFound, http.StatusNotFound)
		return
	}
	body, ok := jsonBody(r)
	if !ok {
		fail(w, apierr.BadJSON, http.StatusBadRequest)
		return
	}
	ctx := r.Context()

	inviteToken, hasToken := body.String("inviteToken")
	var invite *InviteDetails
	if hasToken {
		var err error
		if invite, err = s.deps.Invites.Read(ctx, inviteToken); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	mode := s.auth.RegistrationMode()
	open, err := s.auth.RegistrationOpen(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	firstEver := open && mode == config.RegistrationClosed

	if invite == nil && mode == config.RegistrationClosed && !firstEver {
		fail(w, apierr.RegistrationClosed, http.StatusForbidden)
		return
	}

	throttleKey := auth.ClientKey(r, "register")
	if s.auth.TooManyAttempts(throttleKey) {
		fail(w, apierr.Throttled, http.StatusTooManyRequests)
		return
	}

	email, _ := body.String("email")
	name, _ := body.String("name")
	name = jsstr.Trim(name)
	password, _ := body.String("password")

	if !auth.IsValidEmail(email) {
		fail(w, apierr.InvalidEmail, http.StatusBadRequest)
		return
	}
	if invite != nil && invite.targetEmail != "" && !strings.EqualFold(invite.targetEmail, jsstr.Trim(email)) {
		fail(w, apierr.InviteExpired, http.StatusNotFound)
		return
	}
	if n := jsstr.Len(name); n == 0 || n > 80 {
		fail(w, apierr.NameLength, http.StatusBadRequest)
		return
	}
	if problem := auth.PasswordProblem(password); problem != "" {
		fail(w, problem, http.StatusBadRequest)
		return
	}

	s.auth.RecordAttempt(throttleKey)

	// An invitation is an approval: the trip's owner vouches for them. A
	// plain request in "approval" mode waits for the admin instead.
	approved := invite != nil || mode == config.RegistrationOpen

	user, err := s.auth.CreateUser(ctx, email, name, password, approved)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if user == nil {
		fail(w, apierr.EmailTaken, http.StatusConflict)
		return
	}

	// No session for an account nobody has let in yet.
	if !approved && user.ApprovedAt == nil {
		writeJSON(w, http.StatusOK, orderedObject{{"pending", true}, {"user", nil}})
		return
	}

	if err := s.auth.CreateSession(ctx, w, user.ID); err != nil {
		s.internalError(w, r, err)
		return
	}

	// Redeemed after the account exists, so the invited person lands inside.
	var tripID *string
	if invite != nil && hasToken {
		if tripID, err = s.redeem(r, inviteToken, user); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, signedIn{User: user.Public(), TripID: tripID})
}

// logout is POST /api/auth/logout. With a provider it also returns the
// provider's end-session URL, so that "Sign out" really signs out instead of
// letting the next "Sign in" through without a password. POST, and
// origin-checked: a GET would let any image on any page sign you out.
func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if !s.isSameOriginMutation(r) {
		fail(w, apierr.CrossOrigin, http.StatusForbidden)
		return
	}
	if err := s.auth.DestroySession(w, r); err != nil {
		s.internalError(w, r, err)
		return
	}
	next := "/"
	if s.cfg.OIDCConfigured() {
		next = "/?signed_out=1"
		// A provider that does not answer must not leave sign-out half done:
		// our own session is already gone.
		if u, err := s.deps.SessionEnder.EndSessionURL(r.Context()); err == nil && u != "" {
			next = u
		}
	}
	writeJSON(w, http.StatusOK, orderedObject{{"ok", true}, {"next", next}})
}

// meUser is publicUser(user) plus `admin`.
type meUser struct {
	auth.PublicUser
	Admin bool `json:"admin"`
}

type meUsage struct {
	Trips     int  `json:"trips"`
	TripLimit *int `json:"tripLimit"`
}

type meResponse struct {
	User             meUser  `json:"user"`
	PendingApprovals int     `json:"pendingApprovals"`
	OCR              string  `json:"ocr"`
	Usage            meUsage `json:"usage"`
}

// me is GET /api/auth/me: who is signed in and how much of the plan they use;
// without a session, whether the sign-up form is worth showing.
func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	user, ok := s.currentUser(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	if user == nil {
		open, err := s.auth.RegistrationOpen(ctx)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, orderedObject{{"user", nil}, {"registrationOpen", open}})
		return
	}

	admin := s.auth.IsAdmin(user)
	pending := 0
	if admin {
		list, err := s.auth.PendingUsers(ctx)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		pending = len(list)
	}
	trips, err := store.OwnedTripCount(ctx, s.db, user.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	var limit *int
	if user.Plan == "free" && s.cfg.FreeTripLimit > 0 {
		l := s.cfg.FreeTripLimit
		limit = &l
	}
	writeJSON(w, http.StatusOK, meResponse{
		User:             meUser{PublicUser: user.Public(), Admin: admin},
		PendingApprovals: pending,
		OCR:              s.cfg.OCRMode(),
		Usage:            meUsage{Trips: trips, TripLimit: limit},
	})
}

// updateMe is PATCH /api/auth/me: one's own profile. Only what is sent
// changes; an absent field is not touched.
func (s *Server) updateMe(w http.ResponseWriter, r *http.Request) {
	user, ok := s.currentUser(w, r)
	if !ok {
		return
	}
	if user == nil {
		fail(w, apierr.SigninRequired, http.StatusUnauthorized)
		return
	}
	body, ok := jsonBody(r)
	if !ok {
		fail(w, apierr.BadJSON, http.StatusBadRequest)
		return
	}
	updated, code, err := s.auth.UpdateProfile(r.Context(), user.ID, auth.ProfileUpdate(body))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if code != "" {
		fail(w, code, http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, orderedObject{{"user", updated.Public()}})
}
