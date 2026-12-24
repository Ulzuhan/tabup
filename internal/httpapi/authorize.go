package httpapi

import (
	"net/http"

	"github.com/Ulzuhan/tabup/internal/apierr"
	"github.com/Ulzuhan/tabup/internal/auth"
	"github.com/Ulzuhan/tabup/internal/store"
)

// currentUser is getCurrentUser() for a handler: the signed-in account or
// nil. ok=false means the database failed and the 500 is already written.
func (s *Server) currentUser(w http.ResponseWriter, r *http.Request) (*auth.User, bool) {
	u, err := s.auth.CurrentUser(r)
	if err != nil {
		s.internalError(w, r, err)
		return nil, false
	}
	return u, true
}

// Need is what a trip route requires of the caller.
type Need int

const (
	NeedRead  Need = iota // see it
	NeedWrite             // add to it
	NeedOwn               // delete, reshare, invite: the owner's alone
)

// Authorized is the caller's standing on a trip, once authorizeTrip let them
// through. User is never nil (there is no anonymous access).
type Authorized struct {
	Level store.Access
	User  *auth.User
}

// authorizeTrip is authorizeTrip() of src/lib/authorize.ts, the single gate
// every trip route goes through. On refusal it writes the response and
// returns ok=false:
//
//   - 400 bad_trip_id for an id that is not 8–32 lowercase hex;
//   - 404 not_found for a missing trip AND for one the caller may not see
//     (telling them apart would let anyone probe which ids exist);
//   - 403 not_allowed when writing is needed and not allowed;
//   - 403 owner_only when ownership is needed.
func (s *Server) authorizeTrip(w http.ResponseWriter, r *http.Request, tripID string, need Need) (*Authorized, bool) {
	if !store.IsValidID(tripID) {
		fail(w, apierr.BadTripID, http.StatusBadRequest)
		return nil, false
	}
	user, ok := s.currentUser(w, r)
	if !ok {
		return nil, false
	}
	userID := ""
	if user != nil {
		userID = user.ID
	}
	if expected := r.Header.Get("X-TabUp-Account"); expected != "" && expected != userID {
		fail(w, apierr.SigninRequired, http.StatusUnauthorized)
		return nil, false
	}
	level, err := store.AccessLevel(r.Context(), s.db, tripID, userID)
	if err != nil {
		s.internalError(w, r, err)
		return nil, false
	}
	if !store.CanRead(level) {
		fail(w, apierr.NotFound, http.StatusNotFound)
		return nil, false
	}
	if need == NeedWrite && !store.CanWrite(level) {
		fail(w, apierr.NotAllowed, http.StatusForbidden)
		return nil, false
	}
	if need == NeedOwn && level != store.AccessOwner {
		fail(w, apierr.OwnerOnly, http.StatusForbidden)
		return nil, false
	}
	return &Authorized{Level: level, User: user}, true
}
