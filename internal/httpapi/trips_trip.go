package httpapi

// src/app/api/trips/route.ts and src/app/api/trips/[id]/route.ts.

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/Ulzuhan/tabup/internal/apierr"
	"github.com/Ulzuhan/tabup/internal/auth"
	"github.com/Ulzuhan/tabup/internal/balances"
	"github.com/Ulzuhan/tabup/internal/jsstr"
	"github.com/Ulzuhan/tabup/internal/model"
	"github.com/Ulzuhan/tabup/internal/store"
)

// lockTrips takes the trip lock (see store.Mutex): exclusive to write, shared
// to read. It returns the unlock.
func (s *Server) lockTrips(write bool) func() {
	if write {
		s.trips.mu.Lock()
		return s.trips.mu.Unlock
	}
	s.trips.mu.RLock()
	return s.trips.mu.RUnlock
}

// tripActor is a signed-in account as the activity feed sees it.
func tripActor(u *auth.User) *store.Actor {
	if u == nil {
		return nil
	}
	return &store.Actor{ID: u.ID, Name: u.Name}
}

func tripActorName(u *auth.User) string {
	if u == nil {
		return "?"
	}
	return u.Name
}

func tripPtr[T any](v T) *T { return &v }

// logTripActivity is logActivity(): never fails the caller.
func (s *Server) logTripActivity(ctx context.Context, tripID string, user *auth.User, action string, subject *string) {
	if err := store.LogActivity(ctx, s.db, tripID, tripActor(user), action, subject); err != nil {
		s.logger.Printf("[tabup] Could not record activity: %v", err)
	}
}

// notifyTrip is notify(othersInTrip(tripID, actorID), n).
func (s *Server) notifyTrip(ctx context.Context, tripID, actorID string, n Notification) {
	ids, err := store.OthersInTrip(ctx, s.db, tripID, actorID)
	if err != nil {
		s.logger.Printf("[tabup] notify %s: %v", tripID, err)
		return
	}
	s.deps.Notifier.Notify(ids, n)
}

// tripMembers is `(await getTrip(id))?.members ?? []`.
func (s *Server) tripMembers(ctx context.Context, id string) ([]store.Member, error) {
	trip, err := store.GetTrip(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	if trip == nil {
		return []store.Member{}, nil
	}
	return trip.Members, nil
}

// tripCaught is the `catch (error) { logError(context, error); return fail("save_failed", 500) }`
// that wraps most of a route: run fn, and if it returns an error (having
// written nothing), record it and answer save_failed.
func (s *Server) tripCaught(w http.ResponseWriter, r *http.Request, context string, fn func() error) {
	if err := fn(); err != nil {
		if unavailableSession(w, err) {
			return
		}
		s.logError(r, context, err)
		fail(w, apierr.SaveFailed, http.StatusInternalServerError)
	}
}

// ─── GET /api/trips ───────────────────────────────────────────────────

func (s *Server) listTrips(w http.ResponseWriter, r *http.Request) {
	r = s.auth.BeforeTripLock(r)
	defer s.lockTrips(false)()
	s.tripCaught(w, r, "GET /api/trips", func() error {
		// Only ever the caller's own trips.
		user, err := s.auth.CurrentUser(r)
		if err != nil {
			return err
		}
		if user == nil {
			fail(w, apierr.SigninRequired, http.StatusUnauthorized)
			return nil
		}
		trips, err := store.ListTrips(r.Context(), s.db, user.ID)
		if err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, orderedObject{{"trips", trips}})
		return nil
	})
}

// ─── POST /api/trips ──────────────────────────────────────────────────

type tripCreated struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Kind      string         `json:"kind"`
	Members   []store.Member `json:"members"`
	CreatedAt int64          `json:"createdAt"`
}

func (s *Server) createTrip(w http.ResponseWriter, r *http.Request) {
	tripBufferBody(r)
	r = s.auth.BeforeTripLock(r)
	defer s.lockTrips(true)()
	ctx := r.Context()
	s.tripCaught(w, r, "POST /api/trips", func() error {
		// Every trip belongs to an account: this is the one place that
		// decides a trip exists at all.
		user, err := s.auth.CurrentUser(r)
		if err != nil {
			return err
		}
		if user == nil {
			fail(w, apierr.SigninRequired, http.StatusUnauthorized)
			return nil
		}
		if expected := r.Header.Get("X-TabUp-Account"); expected != "" && expected != user.ID {
			fail(w, apierr.SigninRequired, http.StatusUnauthorized)
			return nil
		}
		if limit := s.cfg.FreeTripLimit; limit > 0 && user.Plan == "free" {
			owned, err := store.OwnedTripCount(ctx, s.db, user.ID)
			if err != nil {
				return err
			}
			if owned >= limit {
				fail(w, apierr.TripLimit, http.StatusPaymentRequired, Field{"limit", limit})
				return nil
			}
		}

		body, ok := jsonBody(r)
		if !ok {
			fail(w, apierr.BadJSON, http.StatusBadRequest)
			return nil
		}
		name, isString := body.Raw("name").(string)
		if !isString || name == "" || jsstr.Len(jsstr.Trim(name)) == 0 {
			fail(w, apierr.NameRequired, http.StatusBadRequest)
			return nil
		}

		// Anyone besides you, and there is no floor.
		var extra []string
		if list, ok := body.Raw("members").([]any); ok {
			for _, m := range list {
				obj, _ := m.(map[string]any)
				n, ok := obj["name"].(string)
				if !ok || jsstr.Len(jsstr.Trim(n)) == 0 || jsstr.Len(jsstr.Trim(n)) > 50 {
					fail(w, apierr.MemberNameLength, http.StatusBadRequest)
					return nil
				}
				extra = append(extra, n)
			}
		}
		// The owner is a participant too, so their name counts.
		seen := map[string]bool{jsstr.Lower(jsstr.Trim(user.Name)): true}
		for _, n := range extra {
			key := jsstr.Lower(jsstr.Trim(n))
			if seen[key] {
				fail(w, apierr.DuplicateName, http.StatusBadRequest)
				return nil
			}
			seen[key] = true
		}

		// `currency = "EUR"` only fills in an absent key; null stays null.
		currency := any("EUR")
		if body.Has("currency") {
			currency = body.Raw("currency")
		}
		code, isString := currency.(string)
		if !isString || !model.IsCurrency(code) {
			fail(w, apierr.InvalidCurrency, http.StatusBadRequest)
			return nil
		}

		kind := "trip"
		if k, ok := body.String("kind"); ok && model.IsTripKind(k) {
			kind = k
		}
		members := make([]store.NewMember, len(extra))
		for i, n := range extra {
			// Offset by one: the owner already took the first emoji.
			members[i] = store.NewMember{Name: jsstr.Trim(n), Emoji: model.Emojis[(i+1)%len(model.Emojis)]}
		}
		cover, isString := body.String("cover")
		if body.Has("cover") && (!isString || !store.ValidCover(cover)) {
			fail(w, apierr.BadJSON, http.StatusBadRequest)
			return nil
		}
		trip, err := store.CreateTrip(ctx, s.db, store.CreateTripInput{
			Cover:     cover,
			Name:      jsstr.Slice(jsstr.Trim(name), 100),
			Kind:      kind,
			Currency:  code,
			Members:   members,
			OwnerID:   user.ID,
			OwnerName: user.Name,
		})
		if err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, tripCreated{
			ID: trip.ID, Name: trip.Name, Kind: trip.Kind, Members: trip.Members, CreatedAt: trip.CreatedAt,
		})
		return nil
	})
}

// ─── GET /api/trips/{id} ──────────────────────────────────────────────

type tripBalanceView struct {
	balances.Balance
	Name  *string `json:"name,omitempty"`
	Emoji *string `json:"emoji,omitempty"`
}

type tripSettlementView struct {
	balances.Settlement
	FromName  *string `json:"fromName,omitempty"`
	FromEmoji *string `json:"fromEmoji,omitempty"`
	ToName    *string `json:"toName,omitempty"`
	ToEmoji   *string `json:"toEmoji,omitempty"`
}

type tripView struct {
	PendingInvites int `json:"pendingInvites,omitempty"`
	store.Trip
	Balances      []tripBalanceView    `json:"balances"`
	Settlements   []tripSettlementView `json:"settlements"`
	TotalExpenses float64              `json:"totalExpenses"`
	Access        store.Access         `json:"access"`
	You           *string              `json:"you"`
	YouAccount    *string              `json:"youAccount"`
	Unclaimed     []store.FreeMember   `json:"unclaimed"`
}

// GET — the trip with balances and the minimal set of settlements.
func (s *Server) getTrip(w http.ResponseWriter, r *http.Request) {
	r = s.auth.BeforeTripLock(r)
	defer s.lockTrips(false)()
	ctx := r.Context()
	id := r.PathValue("id")
	authz, ok := s.authorizeTrip(w, r, id, NeedRead)
	if !ok {
		return
	}
	if s.unchanged(w, r, authz.User.ID, id, string(authz.Level)) {
		return
	}
	view, err := s.tripView(ctx, id, authz)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if view == nil {
		fail(w, apierr.NotFound, http.StatusNotFound)
		return
	}
	// Personal presentation belongs to the reader, never to the
	// shared ledger or its version. The response is account-scoped.
	if pref, err := store.GroupPreference(ctx, s.db, authz.User.ID, id); err == nil && pref != nil && pref.Cover != "" {
		w.Header().Set("X-TabUp-Cover", pref.Cover)
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) tripView(ctx context.Context, id string, authz *Authorized) (*tripView, error) {
	trip, err := store.GetTrip(ctx, s.db, id)
	if err != nil || trip == nil {
		return nil, err
	}
	if err := store.AttachHistory(ctx, s.db, trip); err != nil {
		return nil, err
	}
	maths := trip.Maths()
	view := &tripView{Trip: *trip, Balances: []tripBalanceView{}, Settlements: []tripSettlementView{}}

	// Names and emojis are attached so the UI does not have to cross-reference.
	nameOf := func(memberID string) (*string, *string) {
		if m := trip.Member(memberID); m != nil {
			return tripPtr(m.Name), tripPtr(m.Emoji)
		}
		return nil, nil
	}
	for _, b := range balances.Statement(maths) {
		name, emoji := nameOf(b.MemberID)
		view.Balances = append(view.Balances, tripBalanceView{Balance: b, Name: name, Emoji: emoji})
	}
	for _, st := range balances.CalculateSettlements(maths) {
		fromName, fromEmoji := nameOf(st.From)
		toName, toEmoji := nameOf(st.To)
		view.Settlements = append(view.Settlements, tripSettlementView{Settlement: st,
			FromName: fromName, FromEmoji: fromEmoji, ToName: toName, ToEmoji: toEmoji})
	}

	total := balances.Total(maths)
	view.TotalExpenses = total

	user := authz.User
	you, err := store.MemberForUser(ctx, s.db, id, user.ID)
	if err != nil {
		return nil, err
	}
	isOwner := authz.Level == store.AccessOwner
	writtenExpenses, writtenPayments, err := store.AuthoredBy(ctx, s.db, id, user.ID)
	if err != nil {
		return nil, err
	}

	emails := map[string]string{}
	if isOwner {
		if view.PendingInvites, err = store.PendingInvites(ctx, s.db, id); err != nil {
			return nil, err
		}
		if emails, err = store.MemberEmails(ctx, s.db, id); err != nil {
			return nil, err
		}
	}
	authors, err := store.ExpenseAuthors(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	comments, err := store.CommentCounts(ctx, s.db, id)
	if err != nil {
		return nil, err
	}

	view.Members = make([]store.Member, len(trip.Members))
	for i, m := range trip.Members {
		if email, ok := emails[m.ID]; ok {
			m.AccountEmail = tripPtr(email)
		}
		view.Members[i] = m
	}
	view.Expenses = make([]store.Expense, len(trip.Expenses))
	for i, e := range trip.Expenses {
		// Whoever typed it, and whoever it says paid.
		key, author := writtenExpenses[e.ID]
		e.ClientID = key
		mine := isOwner || author || (you != nil && e.PaidBy == you.ID)
		e.Mine = &mine
		// Only when it differs from the payer.
		if author, ok := authors[e.ID]; ok {
			payer := trip.Member(e.PaidBy)
			if payer == nil || payer.Name != author {
				e.By = tripPtr(author)
			}
		}
		e.Comments = tripPtr(comments[e.ID])
		view.Expenses[i] = e
	}
	view.Payments = make([]store.Payment, len(trip.Payments))
	for i, p := range trip.Payments {
		key, author := writtenPayments[p.ID]
		p.ClientID = key
		mine := isOwner || author
		p.Mine = &mine
		view.Payments[i] = p
	}

	view.Access = authz.Level
	view.YouAccount = tripPtr(user.ID)
	if you != nil {
		view.You = tripPtr(you.ID)
		view.Unclaimed = []store.FreeMember{}
	} else if view.Unclaimed, err = store.UnlinkedMembers(ctx, s.db, id); err != nil {
		return nil, err
	}
	return view, nil
}

// ─── DELETE /api/trips/{id} ───────────────────────────────────────────

func (s *Server) deleteTrip(w http.ResponseWriter, r *http.Request) {
	// No body to read, so application/json does not cover this one.
	if !s.isSameOriginMutation(r) {
		fail(w, apierr.CrossOrigin, http.StatusForbidden)
		return
	}
	r = s.auth.BeforeTripLock(r)
	defer s.lockTrips(true)()
	id := r.PathValue("id")
	if _, ok := s.authorizeOpenTrip(w, r, id, NeedOwn); !ok {
		return
	}
	deleted, err := store.DeleteTrip(r.Context(), s.db, id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !deleted {
		fail(w, apierr.NotFound, http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, orderedObject{{"success", true}})
}

// ─── PATCH /api/trips/{id} ────────────────────────────────────────────

// tripOwnerOnlyKeys are what only the owner may send, checked before anything is
// written so that a request either all goes through or none of it does.
var tripOwnerOnlyKeys = []string{"addByEmail", "addMembers", "removeMembers", "transferOwner", "name", "kind", "budget"}

// PATCH — the trip itself and who is in it: the owner's, except one's own
// alias.
func (s *Server) updateTrip(w http.ResponseWriter, r *http.Request) {
	tripBufferBody(r)
	r = s.auth.BeforeTripLock(r)
	defer s.lockTrips(true)()
	ctx := r.Context()
	id := r.PathValue("id")
	authz, ok := s.authorizeTrip(w, r, id, NeedRead)
	if !ok {
		return
	}
	trip, err := store.GetTrip(ctx, s.db, id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if trip == nil {
		fail(w, apierr.NotFound, http.StatusNotFound)
		return
	}
	s.tripCaught(w, r, "PATCH /api/trips/[id]", func() error {
		return s.patchTrip(ctx, w, r, id, trip, authz)
	})
}

func (s *Server) patchTrip(ctx context.Context, w http.ResponseWriter, r *http.Request, id string,
	trip *store.Trip, authz *Authorized) error {

	isOwner := authz.Level == store.AccessOwner
	user := authz.User
	body, ok := jsonBody(r)
	if !ok {
		fail(w, apierr.BadJSON, http.StatusBadRequest)
		return nil
	}
	if body.Has("settlement") {
		return s.settlementAction(ctx, w, r, trip, authz, body)
	}
	if trip.ClosedAt != 0 {
		closedError(w)
		return nil
	}
	if !isOwner {
		for _, key := range tripOwnerOnlyKeys {
			if body.Has(key) {
				fail(w, apierr.OwnerOnly, http.StatusForbidden)
				return nil
			}
		}
	}

	// Handing the trip to somebody else in it.
	if to, ok := body.String("transferOwner"); ok {
		target := trip.Member(to)
		result, err := store.TransferOwnership(ctx, s.db, id, to)
		if err != nil {
			return err
		}
		switch result {
		case store.TransferMissing:
			fail(w, apierr.NotFound, http.StatusNotFound)
			return nil
		case store.TransferNotAnAccount:
			fail(w, apierr.NotAnAccount, http.StatusBadRequest)
			return nil
		}
		var subject *string
		if target != nil {
			subject = tripPtr(target.Name)
		}
		s.logTripActivity(ctx, id, user, "tripOwner", subject)
		members, err := s.tripMembers(ctx, id)
		if err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, orderedObject{{"members", members}})
		return nil
	}

	// Adding somebody by email: a seat in the split and a way in.
	if raw, ok := body.String("addByEmail"); ok {
		return s.addByEmail(ctx, w, id, trip, user, raw)
	}

	// Adding somebody by name alone: a column with a label on it.
	if list, ok := body.Raw("addMembers").([]any); ok {
		var names []string
		for _, n := range list {
			if str, ok := n.(string); ok {
				if l := jsstr.Len(jsstr.Trim(str)); l > 0 && l <= 50 {
					names = append(names, str)
				}
			}
		}
		if len(names) == 0 {
			writeJSON(w, http.StatusBadRequest, orderedObject{{"error", "addMembers must contain non-empty strings"}})
			return nil
		}
		existing := map[string]bool{}
		for _, m := range trip.Members {
			existing[jsstr.Lower(m.Name)] = true
		}
		var duplicates []string
		for _, n := range names {
			if existing[jsstr.Lower(jsstr.Trim(n))] {
				duplicates = append(duplicates, n)
			}
		}
		if len(duplicates) > 0 {
			fail(w, apierr.DuplicateName, http.StatusBadRequest, Field{"names", duplicates})
			return nil
		}
		for i, n := range names {
			emoji := model.Emojis[(len(trip.Members)+i)%len(model.Emojis)]
			if _, err := store.AddMember(ctx, s.db, id, jsstr.Trim(n), emoji, ""); err != nil {
				return err
			}
			s.logTripActivity(ctx, id, user, "memberAdded", tripPtr(jsstr.Trim(n)))
		}
	}

	// Renaming a participant: your own alias, or (for the owner) a free name.
	if rm := body.Raw("renameMember"); rm != nil {
		var memberID, name any
		isObject := false
		switch x := rm.(type) {
		case map[string]any:
			isObject, memberID, name = true, x["id"], x["name"]
		case []any:
			isObject = true
		}
		if isObject {
			mid, ok1 := memberID.(string)
			nm, ok2 := name.(string)
			if !ok1 || !ok2 || jsstr.Trim(nm) == "" {
				fail(w, apierr.MissingField, http.StatusBadRequest)
				return nil
			}
			target := trip.Member(mid)
			if target == nil {
				fail(w, apierr.NotFound, http.StatusNotFound)
				return nil
			}
			isMine := target.UserID != nil && *target.UserID == user.ID
			isFree := target.UserID == nil || *target.UserID == ""
			if !isMine && !(isOwner && isFree) {
				fail(w, apierr.NameNotYours, http.StatusForbidden)
				return nil
			}
			taken, err := store.MemberNameTaken(ctx, s.db, id, nm, mid)
			if err != nil {
				return err
			}
			if taken {
				fail(w, apierr.DuplicateName, http.StatusBadRequest, Field{"names", []string{jsstr.Trim(nm)}})
				return nil
			}
			if _, err := store.RenameMember(ctx, s.db, id, mid, nm); err != nil {
				return err
			}
			// Setting one's own alias is nobody else's business.
			if !isMine {
				s.logTripActivity(ctx, id, user, "memberRenamed", tripPtr(jsstr.Trim(nm)))
			}
		}
	}

	if kind, ok := body.String("kind"); ok && model.IsTripKind(kind) {
		if _, err := store.UpdateTripMeta(ctx, s.db, id, store.TripMeta{Kind: &kind}); err != nil {
			return err
		}
	}

	if name, ok := body.String("name"); ok && jsstr.Len(jsstr.Trim(name)) > 0 {
		newName := jsstr.Slice(jsstr.Trim(name), 100)
		if _, err := store.UpdateTripMeta(ctx, s.db, id, store.TripMeta{Name: &newName}); err != nil {
			return err
		}
		s.logTripActivity(ctx, id, user, "tripRenamed", tripPtr(newName))
	}

	// null clears it; a number sets it; absent leaves it alone.
	if body.Has("budget") {
		var parsed *float64
		if !body.IsNull("budget") {
			n := tripNumber(body.Raw("budget"))
			if !jsstr.IsFinite(n) || n <= 0 || n > 1e9 {
				fail(w, apierr.BudgetRange, http.StatusBadRequest)
				return nil
			}
			parsed = &n
		}
		if _, err := store.UpdateTripMeta(ctx, s.db, id, store.TripMeta{SetBudget: true, Budget: parsed}); err != nil {
			return err
		}
		action := "tripBudget"
		if parsed == nil {
			action = "tripBudgetCleared"
		}
		s.logTripActivity(ctx, id, user, action, nil)
	}

	released := 0
	if list, ok := body.Raw("removeMembers").([]any); ok {
		var ids []string
		var going []store.Member
		for _, v := range list {
			memberID, isString := v.(string)
			if !isString {
				continue
			}
			ids = append(ids, memberID)
			if m := trip.Member(memberID); m != nil {
				going = append(going, *m)
			}
		}
		result, err := store.RemoveMembers(ctx, s.db, id, ids)
		if err != nil {
			return err
		}
		released = result.Released
		if result.Refused != nil {
			if result.Refused.Reason == "owner" {
				fail(w, apierr.NeedsOwner, http.StatusBadRequest)
				return nil
			}
			// Named, because "somebody has a balance" leaves the owner hunting.
			fail(w, apierr.SettleFirst, http.StatusConflict, Field{"names", result.Refused.Names})
			return nil
		}
		for _, m := range going {
			stepped := m.UserID != nil && *m.UserID != "" && (m.InTrip == nil || *m.InTrip)
			action := "memberDeleted"
			if stepped {
				action = "memberLeft"
			}
			s.logTripActivity(ctx, id, user, action, tripPtr(m.Name))
		}
	}

	members, err := s.tripMembers(ctx, id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, orderedObject{{"members", members}, {"released", released}})
	return nil
}

// addByEmail is the addByEmail branch of PATCH /api/trips/{id}.
func (s *Server) addByEmail(ctx context.Context, w http.ResponseWriter, id string, trip *store.Trip,
	user *auth.User, raw string) error {

	email := auth.NormalizeEmail(raw)
	if !auth.IsValidEmail(email) {
		fail(w, apierr.InvalidEmail, http.StatusBadRequest)
		return nil
	}

	target, err := s.auth.UserByEmail(ctx, email)
	if err != nil {
		return err
	}
	if target != nil {
		seat, err := store.MemberForUser(ctx, s.db, id, target.ID)
		if err != nil {
			return err
		}
		// Somebody who was taken out keeps their seat: inviting them back
		// returns them to it. Whether they can still open the trip is the
		// question, not whether they have a seat.
		if seat != nil {
			level, err := store.AccessLevel(ctx, s.db, id, target.ID)
			if err != nil {
				return err
			}
			if level != store.AccessNone {
				fail(w, apierr.AlreadyInTrip, http.StatusConflict)
				return nil
			}
		}
		store.GrantAccess(ctx, s.db, id, target.ID)
		member := seat
		if member == nil {
			if member, err = store.SeatUser(ctx, s.db, id, target.ID, target.Name); err != nil {
				return err
			}
		}
		if member == nil {
			fail(w, apierr.SaveFailed, http.StatusInternalServerError)
			return nil
		}
		action := "memberAdded"
		if seat != nil {
			action = "memberReturned"
		}
		s.logTripActivity(ctx, id, user, action, tripPtr(member.Name))
		// Being put in a group is otherwise completely silent.
		s.deps.Notifier.Notify([]string{target.ID}, Notification{
			Action: "joined", Trip: trip.Name, Actor: tripActorName(user), Subject: "", URL: "/trip/" + id,
		})
		members, err := s.tripMembers(ctx, id)
		if err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, orderedObject{{"members", members}, {"invite", nil}})
		return nil
	}

	// Already invited and not yet arrived: the same link, the same seat.
	waiting, err := store.PendingInviteFor(ctx, s.db, id, email)
	if err != nil {
		return err
	}
	if waiting != nil {
		writeJSON(w, http.StatusOK, orderedObject{
			{"members", trip.Members},
			{"invite", store.Invite{Token: waiting.Token, ExpiresAt: waiting.ExpiresAt}},
		})
		return nil
	}

	// Nobody holds that address yet: the seat is made anyway, and the
	// invitation bound to it. The part before the @ is a starting point.
	proposed, _, _ := strings.Cut(email, "@")
	name := jsstr.Slice(proposed, 50)
	for n := 2; ; n++ {
		taken, err := store.MemberNameTaken(ctx, s.db, id, name, "")
		if err != nil {
			return err
		}
		if !taken {
			break
		}
		name = jsstr.Slice(proposed, 46) + " " + strconv.Itoa(n)
	}
	member, err := store.AddMember(ctx, s.db, id, name, model.Emojis[len(trip.Members)%len(model.Emojis)], "")
	if err != nil {
		return err
	}
	if member == nil {
		fail(w, apierr.SaveFailed, http.StatusInternalServerError)
		return nil
	}
	s.logTripActivity(ctx, id, user, "memberInvited", tripPtr(member.Name))
	members, err := s.tripMembers(ctx, id)
	if err != nil {
		return err
	}
	invite, err := store.CreateInvite(ctx, s.db, id, member.ID, email)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, orderedObject{{"members", members}, {"invite", invite}})
	return nil
}
