package httpapi

// Comments, claiming a seat, the activity feed, how to pay somebody,
// invitations and joining: src/app/api/trips/[id]/{comment,claim,activity,
// pay-to,invite}/route.ts and src/app/api/join/route.ts.

import (
	"context"
	"database/sql"
	"net/http"

	"github.com/Ulzuhan/tabup/internal/apierr"
	"github.com/Ulzuhan/tabup/internal/auth"
	"github.com/Ulzuhan/tabup/internal/jsstr"
	"github.com/Ulzuhan/tabup/internal/store"
)

// ─── Comments ─────────────────────────────────────────────────────────

// GET /api/trips/{id}/comment?expenseId=
func (s *Server) listComments(w http.ResponseWriter, r *http.Request) {
	r = s.auth.BeforeTripLock(r)
	defer s.lockTrips(false)()
	id := r.PathValue("id")
	authz, ok := s.authorizeTrip(w, r, id, NeedRead)
	if !ok {
		return
	}
	comments, err := store.ReadComments(r.Context(), s.db, id, r.URL.Query().Get("expenseId"),
		store.Caller{ID: authz.User.ID, IsOwner: authz.Level == store.AccessOwner})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, orderedObject{{"comments", comments}})
}

// POST /api/trips/{id}/comment: saying something about an expense, which
// needs no permission beyond being in the trip.
func (s *Server) addComment(w http.ResponseWriter, r *http.Request) {
	tripBufferBody(r)
	r = s.auth.BeforeTripLock(r)
	defer s.lockTrips(true)()
	ctx := r.Context()
	id := r.PathValue("id")
	authz, ok := s.authorizeOpenTrip(w, r, id, NeedWrite)
	if !ok {
		return
	}
	user := authz.User
	body, ok := jsonBody(r)
	if !ok {
		fail(w, apierr.BadJSON, http.StatusBadRequest)
		return
	}
	expenseID, ok1 := body.String("expenseId")
	text, ok2 := body.String("body")
	if !ok1 || !ok2 {
		fail(w, apierr.MissingField, http.StatusBadRequest)
		return
	}

	s.tripCaught(w, r, "POST /api/trips/[id]/comment", func() error {
		// What they are called in this trip, not on their account.
		authorName := user.Name
		seat, err := store.MemberForUser(ctx, s.db, id, user.ID)
		if err != nil {
			return err
		}
		if seat != nil {
			authorName = seat.Name
		}
		comment, err := store.AddComment(ctx, s.db, id, expenseID, user.ID, authorName, text)
		if err != nil {
			return err
		}
		// Either the expense is not in this trip or the comment was empty.
		if comment == nil {
			fail(w, apierr.NothingToSay, http.StatusBadRequest)
			return nil
		}
		s.logTripActivity(ctx, id, user, "commentAdded", tripPtr(jsstr.Slice(jsstr.Trim(text), 60)))
		trip, err := store.GetTrip(ctx, s.db, id)
		if err != nil {
			return err
		}
		tripName, subject := "", ""
		if trip != nil {
			tripName = trip.Name
			for _, e := range trip.Expenses {
				if e.ID == expenseID {
					subject = e.Description
					break
				}
			}
		}
		s.notifyTrip(ctx, id, user.ID, Notification{
			Action: "comment", Trip: tripName, Actor: comment.AuthorName, Subject: subject, URL: "/trip/" + id,
		})
		writeJSON(w, http.StatusOK, orderedObject{{"comment", comment}})
		return nil
	})
}

// DELETE /api/trips/{id}/comment
func (s *Server) deleteComment(w http.ResponseWriter, r *http.Request) {
	tripBufferBody(r)
	r = s.auth.BeforeTripLock(r)
	defer s.lockTrips(true)()
	id := r.PathValue("id")
	authz, ok := s.authorizeOpenTrip(w, r, id, NeedWrite)
	if !ok {
		return
	}
	body, ok := jsonBody(r)
	if !ok {
		fail(w, apierr.BadJSON, http.StatusBadRequest)
		return
	}
	commentID, isString := body.String("commentId")
	if !isString {
		fail(w, apierr.MissingField, http.StatusBadRequest, Field{"field", "commentId"})
		return
	}
	result, err := store.DeleteComment(r.Context(), s.db, id, commentID,
		store.Caller{ID: authz.User.ID, IsOwner: authz.Level == store.AccessOwner})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	switch result {
	case store.AuthorMissing:
		fail(w, apierr.NotFound, http.StatusNotFound)
	case store.AuthorForbidden:
		fail(w, apierr.AuthorOnly, http.StatusForbidden)
	default:
		writeJSON(w, http.StatusOK, orderedObject{{"success", true}})
	}
}

// ─── Saying which participant you are ─────────────────────────────────

// GET /api/trips/{id}/claim
func (s *Server) claimCandidates(w http.ResponseWriter, r *http.Request) {
	r = s.auth.BeforeTripLock(r)
	defer s.lockTrips(false)()
	ctx := r.Context()
	id := r.PathValue("id")
	authz, ok := s.authorizeTrip(w, r, id, NeedRead)
	if !ok {
		return
	}
	mine, err := store.MemberForUser(ctx, s.db, id, authz.User.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	var you *string
	candidates := []store.FreeMember{}
	if mine != nil {
		you = tripPtr(mine.ID)
	} else if candidates, err = store.UnlinkedMembers(ctx, s.db, id); err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, orderedObject{{"you", you}, {"candidates", candidates}})
}

// POST /api/trips/{id}/claim: {memberId} to claim a free name, or
// {create: true, name?} to join as oneself.
func (s *Server) claimMember(w http.ResponseWriter, r *http.Request) {
	tripBufferBody(r)
	r = s.auth.BeforeTripLock(r)
	defer s.lockTrips(true)()
	ctx := r.Context()
	id := r.PathValue("id")
	// Being in the trip is enough: this is about identity.
	authz, ok := s.authorizeOpenTrip(w, r, id, NeedRead)
	if !ok {
		return
	}
	user := authz.User
	body, ok := jsonBody(r)
	if !ok {
		fail(w, apierr.BadJSON, http.StatusBadRequest)
		return
	}

	// Already seated: answering twice is a stale tab, not an error.
	existing, err := store.MemberForUser(ctx, s.db, id, user.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if existing != nil {
		writeJSON(w, http.StatusOK, orderedObject{{"member", existing}})
		return
	}

	s.tripCaught(w, r, "POST /api/trips/[id]/claim", func() error {
		if tripTruthy(body.Raw("create")) {
			alias := ""
			if name, ok := body.String("name"); ok {
				alias = jsstr.Slice(jsstr.Trim(name), 50)
			}
			if alias == "" {
				alias = user.Name
			}
			member, err := store.SeatUser(ctx, s.db, id, user.ID, alias)
			if err != nil {
				return err
			}
			if member == nil {
				fail(w, apierr.SaveFailed, http.StatusInternalServerError)
				return nil
			}
			s.logTripActivity(ctx, id, user, "memberJoined", tripPtr(member.Name))
			writeJSON(w, http.StatusOK, orderedObject{{"member", member}})
			return nil
		}

		memberID, isString := body.String("memberId")
		if !isString {
			fail(w, apierr.MissingField, http.StatusBadRequest)
			return nil
		}
		member, err := store.ClaimMember(ctx, s.db, id, memberID, user.ID, false)
		if err != nil {
			return err
		}
		if member == nil {
			// Somebody else got there first, or the name is not free any more.
			fail(w, apierr.MemberTaken, http.StatusConflict)
			return nil
		}
		s.logTripActivity(ctx, id, user, "memberClaimed", tripPtr(member.Name))
		writeJSON(w, http.StatusOK, orderedObject{{"member", member}})
		return nil
	})
}

// ─── Feed and payment details ─────────────────────────────────────────

// GET /api/trips/{id}/activity: what has happened, newest first.
func (s *Server) tripActivity(w http.ResponseWriter, r *http.Request) {
	r = s.auth.BeforeTripLock(r)
	defer s.lockTrips(false)()
	id := r.PathValue("id")
	if _, ok := s.authorizeTrip(w, r, id, NeedRead); !ok {
		return
	}
	entries, err := store.ReadActivity(r.Context(), s.db, id, 100)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, orderedObject{{"entries", entries}})
}

// GET /api/trips/{id}/pay-to?member=: how somebody in the trip wants to be
// paid.
func (s *Server) tripPayTo(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	r = s.auth.BeforeTripLock(r)
	defer s.lockTrips(false)()
	id := r.PathValue("id")
	if _, ok := s.authorizeTrip(w, r, id, NeedRead); !ok {
		return
	}
	payTo, err := store.PayToFor(r.Context(), s.db, id, r.URL.Query().Get("member"))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, orderedObject{{"payTo", payTo}})
}

// ─── Invitations ──────────────────────────────────────────────────────

// POST /api/trips/{id}/invite: an invitation link. Owners only.
func (s *Server) createInvite(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !s.isSameOriginMutation(r) {
		fail(w, apierr.CrossOrigin, http.StatusForbidden)
		return
	}
	named := r.ContentLength != 0
	if named {
		tripBufferBody(r)
	}
	r = s.auth.BeforeTripLock(r)
	defer s.lockTrips(true)()
	id := r.PathValue("id")
	authz, ok := s.authorizeOpenTrip(w, r, id, NeedOwn)
	if !ok {
		return
	}
	if named {
		body, parsed := jsonBody(r)
		if !parsed {
			fail(w, apierr.BadJSON, http.StatusBadRequest)
			return
		}
		// Older clients send either no body or an empty JSON object.
		if len(body) > 0 {
			s.seatInvitations(w, r, id, authz.User, body)
			return
		}
	}
	invite, err := store.CreateInvite(r.Context(), s.db, id, "", "")
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if invite == nil {
		fail(w, apierr.SaveFailed, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, invite)
}

// tripInviteToken is what readInvite() could look up of a token from a body: a
// string as it is, a number as its digits; nothing else names a token.
func tripInviteToken(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		if x == 0 {
			return "" // falsy: readInvite answers null at once
		}
		return tripNumberString(x)
	}
	return ""
}

// POST /api/join: redeems an invitation for whoever is signed in.
func (s *Server) joinTrip(w http.ResponseWriter, r *http.Request) {
	tripBufferBody(r)
	r = s.auth.BeforeTripLock(r)
	defer s.lockTrips(true)()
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
	joined, err := store.RedeemInvite(r.Context(), s.db, tripInviteToken(body.Raw("token")),
		store.Joiner{ID: user.ID, Name: user.Name, Email: user.Email})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if joined == nil {
		fail(w, apierr.InviteExpired, http.StatusNotFound)
		return
	}
	// memberId is null only when the trip still holds names typed before they
	// arrived, one of which may be theirs; the trip screen asks.
	writeJSON(w, http.StatusOK, joined)
}

// StoreInvites is the Invites dependency backed by the trips store: what
// login, register and the /join/{token} page use.
type StoreInvites struct {
	DB *sql.DB
}

// NewInvites returns the Invites implementation for a database.
func NewInvites(sqlDB *sql.DB) Invites { return StoreInvites{DB: sqlDB} }

// Read is readInvite(token).
func (i StoreInvites) Read(ctx context.Context, token string) (*InviteDetails, error) {
	return i.readFor(ctx, token, nil)
}

// Redeem is redeemInvite(token, user).
func (i StoreInvites) Redeem(ctx context.Context, token string, user *auth.User) (*RedeemedInvite, error) {
	if user == nil {
		return nil, nil
	}
	mu := store.Mutex(i.DB)
	mu.Lock()
	defer mu.Unlock()
	joined, err := store.RedeemInvite(ctx, i.DB, token, store.Joiner{ID: user.ID, Name: user.Name, Email: user.Email})
	if err != nil || joined == nil {
		return nil, err
	}
	return &RedeemedInvite{TripID: joined.TripID, MemberID: joined.MemberID}, nil
}
