package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/Ulzuhan/tabup/internal/apierr"
	"github.com/Ulzuhan/tabup/internal/auth"
	"github.com/Ulzuhan/tabup/internal/balances"
	"github.com/Ulzuhan/tabup/internal/jsstr"
	"github.com/Ulzuhan/tabup/internal/store"
)

// The legacy empty POST still issues a general link. Named links are
// managed separately so the group response and its offline cache never
// carry bearer tokens.
func (s *Server) seatInvitations(w http.ResponseWriter, r *http.Request, id string, owner *auth.User, body Body) {
	ctx := r.Context()
	action, _ := body.String("action")
	switch action {
	case "list":
		active, err := store.PersonalInvites(ctx, s.db, id)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		free, err := store.UnlinkedMembers(ctx, s.db, id)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		ids := make([]string, 0, len(free))
		for _, seat := range free {
			ids = append(ids, seat.ID)
		}
		writeJSON(w, http.StatusOK, orderedObject{{"invites", active}, {"available", ids}})
	case "issue":
		member, _ := body.String("memberId")
		name, _ := body.String("name")
		name = jsstr.Trim(name)
		if (member == "") == (name == "") || jsstr.Len(name) > 50 {
			fail(w, apierr.InvalidMember, http.StatusBadRequest)
			return
		}
		link, err := store.InviteSeat(ctx, s.db, id, member, name)
		switch {
		case errors.Is(err, store.ErrDuplicateSeat):
			fail(w, apierr.DuplicateName, http.StatusConflict, Field{"names", []string{name}})
		case errors.Is(err, store.ErrSeatUnavailable):
			fail(w, apierr.InvalidMember, http.StatusConflict)
		case err != nil:
			s.internalError(w, r, err)
		default:
			if name != "" {
				s.logTripActivity(ctx, id, owner, "memberInvited", tripPtr(name))
			}
			writeJSON(w, http.StatusOK, link)
		}
	case "revoke":
		token, _ := body.String("token")
		if token == "" || len(token) > 64 {
			fail(w, apierr.BadJSON, http.StatusBadRequest)
			return
		}
		if err := store.RevokeSeatInvite(ctx, s.db, id, token); err != nil {
			s.internalError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, orderedObject{{"ok", true}})
	default:
		fail(w, apierr.BadJSON, http.StatusBadRequest)
	}
}

// Preview only the balance of the invited participant, for a signed-in
// guest holding a live personal link. Re-read the token under the same
// lock as the statement to avoid disclosing a revoked invitation.
func (i StoreInvites) readFor(ctx context.Context, token string, user *auth.User) (*InviteDetails, error) {
	mu := store.Mutex(i.DB)
	mu.RLock()
	defer mu.RUnlock()
	d, err := store.ReadInvite(ctx, i.DB, token)
	if err != nil || d == nil {
		return nil, err
	}
	detail := &InviteDetails{TripID: d.TripID, TripName: d.TripName, MemberID: d.MemberID, MemberName: d.MemberName, ExpiresAt: d.ExpiresAt, targetEmail: d.Email}
	if user == nil || d.MemberID == nil {
		return detail, nil
	}
	seat, err := store.MemberForUser(ctx, i.DB, d.TripID, user.ID)
	if err != nil {
		return nil, err
	}
	if seat != nil {
		detail.AlreadySeated = true
		return detail, nil
	}
	if d.Email != "" && !strings.EqualFold(user.Email, d.Email) {
		return nil, nil
	}
	trip, err := store.GetTrip(ctx, i.DB, d.TripID)
	if err != nil || trip == nil {
		return nil, err
	}
	for _, b := range balances.Statement(trip.Maths()) {
		if b.MemberID == *d.MemberID {
			detail.Balance = &b.Balance
			detail.Currency = trip.Currency
			break
		}
	}
	return detail, nil
}
