package httpapi

// src/app/api/trips/[id]/expense/route.ts and .../payment/route.ts.

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"unicode/utf8"

	"github.com/Ulzuhan/tabup/internal/apierr"
	"github.com/Ulzuhan/tabup/internal/db"
	"github.com/Ulzuhan/tabup/internal/jsstr"
	"github.com/Ulzuhan/tabup/internal/model"
	"github.com/Ulzuhan/tabup/internal/store"
)

// Foreign quotes may call the provider. Release the lock while waiting.
// The caller checks access, participants and the receipt again on return.
func (s *Server) tripConvert(ctx context.Context, amount float64, from any, to string, on int64) (Conversion, bool) {
	code, ok := from.(string)
	if !ok {
		return Conversion{}, false
	}
	if code != to {
		s.trips.mu.Unlock()
		defer s.trips.mu.Lock()
	}
	c, err := s.deps.Rates.Convert(ctx, amount, code, to, on)
	return c, err == nil
}

// tripRowID is what isValidId(String(id)) and the query saw of an id that
// arrived in a body. Only strings and numbers can name a row; anything else
// reads as missing (Node threw binding it, or found nothing).
func tripRowID(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return tripNumberString(x)
	}
	return ""
}

// tripRefuseRow is refuseRow(): turns authorRule's answer into the response.
func tripRefuseRow(w http.ResponseWriter, check store.AuthorCheck, noun string) bool {
	switch check {
	case store.AuthorOK:
		return false
	case store.AuthorMissing:
		fail(w, apierr.NotFound, http.StatusNotFound, Field{"detail", noun + " not found"})
	default:
		fail(w, apierr.AuthorOnly, http.StatusForbidden)
	}
	return true
}

var tripReceiptRE = regexp.MustCompile(`(?i)^[0-9a-f]{8,40}\.(jpe?g|png|webp)$`)

// tripSplitIDs is `splitAmong || trip.members.map((m) => m.id)` followed by
// validateSplit(). ok=false means the response is written; err is the
// TypeError Node threw (and caught as save_failed) for a split that is not
// iterable.
func tripSplitIDs(w http.ResponseWriter, trip *store.Trip, splitAmong any, fallback []string,
	splitShares any, sharesKeys []string) (ids []string, ok bool, err error) {

	if !tripTruthy(splitAmong) {
		ids = fallback
	} else {
		switch x := splitAmong.(type) {
		case []any:
			if len(x) == 0 {
				fail(w, apierr.SplitEmpty, http.StatusBadRequest)
				return nil, false, nil
			}
			for _, sid := range x {
				str, isString := sid.(string)
				if !isString || trip.Member(str) == nil {
					fail(w, apierr.InvalidMember, http.StatusBadRequest, Field{"member", sid})
					return nil, false, nil
				}
				ids = append(ids, str)
			}
		case string:
			// for…of walks a string by code point; no single one is a member id.
			r, _ := utf8.DecodeRuneInString(x)
			fail(w, apierr.InvalidMember, http.StatusBadRequest, Field{"member", string(r)})
			return nil, false, nil
		case map[string]any:
			if n, isNumber := x["length"].(float64); isNumber && n == 0 {
				fail(w, apierr.SplitEmpty, http.StatusBadRequest)
				return nil, false, nil
			}
			return nil, false, tripTypeError("splitIds is not iterable")
		default:
			return nil, false, tripTypeError("splitIds is not iterable")
		}
	}
	if len(ids) == 0 {
		fail(w, apierr.SplitEmpty, http.StatusBadRequest)
		return nil, false, nil
	}
	for _, sid := range ids {
		if trip.Member(sid) == nil {
			fail(w, apierr.InvalidMember, http.StatusBadRequest, Field{"member", sid})
			return nil, false, nil
		}
	}

	// Weights must name somebody in the split and be positive finite numbers.
	var entries []struct {
		key string
		val any
	}
	switch x := splitShares.(type) {
	case map[string]any:
		for _, k := range sharesKeys {
			entries = append(entries, struct {
				key string
				val any
			}{k, x[k]})
		}
	case []any:
		for i, v := range x {
			entries = append(entries, struct {
				key string
				val any
			}{fmt.Sprint(i), v})
		}
	}
	member := map[string]bool{}
	for _, id := range ids {
		if member[id] {
			fail(w, apierr.InvalidMember, http.StatusBadRequest, Field{"member", id})
			return nil, false, nil
		}
		member[id] = true
	}
	for _, e := range entries {
		if !member[e.key] {
			writeJSON(w, http.StatusBadRequest, orderedObject{{"error", `splitShares key "` + e.key + `" not in splitAmong`}})
			return nil, false, nil
		}
		f, isNumber := e.val.(float64)
		if !isNumber || f <= 0 || !jsstr.IsFinite(f) {
			writeJSON(w, http.StatusBadRequest, orderedObject{{"error", `splitShares["` + e.key + `"] must be a positive finite number`}})
			return nil, false, nil
		}
	}
	return ids, true, nil
}

// tripShares is what the insert sees of body.splitShares once validated: an
// object's weights, or nothing (an empty object, and anything that is not an
// object, splits one each).
func tripShares(v any) map[string]float64 {
	obj, ok := v.(map[string]any)
	if !ok || len(obj) == 0 {
		return nil
	}
	out := make(map[string]float64, len(obj))
	for k, val := range obj {
		if f, ok := val.(float64); ok {
			out[k] = f
		}
	}
	return out
}

func tripMemberIDs(trip *store.Trip) []string {
	out := make([]string, len(trip.Members))
	for i, m := range trip.Members {
		out[i] = m.ID
	}
	return out
}

func tripIsCategory(v any) bool {
	id, ok := v.(string)
	if !ok {
		return false
	}
	for _, c := range model.Categories {
		if c.ID == id {
			return true
		}
	}
	return false
}

// loadTripForWrite is loadTrip() of the expense route: write access, then the trip.
func (s *Server) loadTripForWrite(w http.ResponseWriter, r *http.Request, id string) (*Authorized, *store.Trip, bool) {
	authz, ok := s.authorizeOpenTrip(w, r, id, NeedWrite)
	if !ok {
		return nil, nil, false
	}
	trip, err := store.GetTrip(r.Context(), s.db, id)
	if err != nil {
		s.internalError(w, r, err)
		return nil, nil, false
	}
	if trip == nil {
		fail(w, apierr.NotFound, http.StatusNotFound)
		return nil, nil, false
	}
	return authz, trip, true
}

// ─── POST /api/trips/{id}/expense ─────────────────────────────────────

func (s *Server) addExpense(w http.ResponseWriter, r *http.Request) {
	raw := tripBufferBody(r)
	r = s.auth.BeforeTripLock(r)
	defer s.lockTrips(true)()
	ctx := r.Context()
	id := r.PathValue("id")
	authz, trip, ok := s.loadTripForWrite(w, r, id)
	if !ok {
		return
	}
	user := authz.User

	s.tripCaught(w, r, "POST /api/trips/[id]/expense", func() error {
		body, ok := jsonBody(r)
		if !ok {
			fail(w, apierr.BadJSON, http.StatusBadRequest)
			return nil
		}
		if s.replayEntry(w, r, trip, user.ID, body, false) {
			return nil
		}
		description, amount, paidBy := body.Raw("description"), body.Raw("amount"), body.Raw("paidBy")
		if !tripTruthy(description) || !tripTruthy(amount) || !tripTruthy(paidBy) {
			fail(w, apierr.MissingField, http.StatusBadRequest)
			return nil
		}
		parsedAmount, ok := parseEntryAmount(amount)
		if !ok {
			fail(w, apierr.AmountRange, http.StatusBadRequest)
			return nil
		}
		payer, _ := paidBy.(string)
		if trip.Member(payer) == nil || !tripIsString(paidBy, payer) {
			fail(w, apierr.InvalidMember, http.StatusBadRequest, Field{"field", "paidBy"})
			return nil
		}
		var parsedDate *int64
		if body.Has("date") {
			t, ok := tripDateTime(body.Raw("date"))
			if !ok {
				fail(w, apierr.InvalidDate, http.StatusBadRequest)
				return nil
			}
			parsedDate = &t
		}

		ids, ok, err := tripSplitIDs(w, trip, body.Raw("splitAmong"), tripMemberIDs(trip),
			body.Raw("splitShares"), tripObjectKeys(raw, "splitShares"))
		if err != nil || !ok {
			return err
		}

		spentOn := db.NowMS()
		if parsedDate != nil {
			spentOn = *parsedDate
		}
		currency, ok := entryCurrency(w, body, trip.Currency)
		if !ok {
			return nil
		}
		// Into the trip's currency as of the day it was spent; refused rather
		// than guessed when there is no rate.
		conv, ok := s.tripConvert(ctx, parsedAmount, currency, trip.Currency, spentOn)
		if currency != trip.Currency {
			current, _, allowed := s.recheckEntry(w, r, trip, user.ID, append([]string{payer}, ids...)...)
			if !allowed || s.replayEntry(w, r, current, user.ID, body, false) {
				return nil
			}
			trip = current
		}
		if !ok {
			fail(w, apierr.RateUnavailable, http.StatusBadGateway, Field{"from", currency}, Field{"to", trip.Currency})
			return nil
		}
		if !usableConversion(w, body, conv) {
			return nil
		}
		expCurrency := currency

		in := store.ExpenseInput{
			Description:   jsstr.Trim(tripString(description)),
			Amount:        parsedAmount,
			Currency:      expCurrency,
			AmountBase:    conv.Amount,
			PaidBy:        payer,
			SplitAmong:    ids,
			SplitShares:   tripShares(body.Raw("splitShares")),
			Category:      "other",
			Date:          spentOn,
			RateAvailable: conv.RateUsed,
			CreatedBy:     user.ID,
		}
		if tripIsCategory(body.Raw("category")) {
			in.Category = body.Raw("category").(string)
		}
		if expCurrency != trip.Currency && conv.Amount > 0 {
			rate := conv.Rate
			if rate <= 0 {
				rate = parsedAmount / conv.Amount
			}
			in.ExchangeRate = tripPtr(rate)
		}
		if note, ok := body.String("note"); ok && jsstr.Trim(note) != "" {
			in.Note = tripPtr(jsstr.Slice(jsstr.Trim(note), 500))
		}
		// The upload's filename; validated again on read.
		if receipt, ok := body.String("receipt"); ok && tripReceiptRE.MatchString(receipt) {
			in.Receipt = tripPtr(receipt)
		}
		// From queued offline writes, so a retry cannot duplicate it.
		if clientID, ok := body.String("clientId"); ok {
			in.ClientID = tripPtr(clientID)
		}

		in.SplitMode, _ = body.String("splitMode")
		if !in.ValidSplit() {
			fail(w, apierr.BadJSON, http.StatusBadRequest)
			return nil
		}
		expense, err := store.AddExpense(ctx, s.db, id, in)
		if err != nil {
			return err
		}
		if expense == nil {
			fail(w, apierr.SaveFailed, http.StatusInternalServerError)
			return nil
		}
		s.logTripActivity(ctx, id, user, "expenseAdded", tripPtr(expense.Description))
		// Fire and forget: the expense is already saved.
		s.notifyTrip(ctx, id, user.ID, Notification{
			Action: "expense", Trip: trip.Name, Actor: tripActorName(user), Subject: expense.Description,
			URL: "/trip/" + id,
		})
		writeJSON(w, http.StatusOK, expense)
		return nil
	})
}

// ─── PATCH /api/trips/{id}/expense ────────────────────────────────────

func (s *Server) updateExpense(w http.ResponseWriter, r *http.Request) {
	raw := tripBufferBody(r)
	r = s.auth.BeforeTripLock(r)
	defer s.lockTrips(true)()
	ctx := r.Context()
	id := r.PathValue("id")
	authz, trip, ok := s.loadTripForWrite(w, r, id)
	if !ok {
		return
	}
	user := authz.User
	caller := store.Caller{ID: user.ID, IsOwner: authz.Level == store.AccessOwner}

	s.tripCaught(w, r, "PATCH /api/trips/[id]/expense", func() error {
		body, ok := jsonBody(r)
		if !ok {
			fail(w, apierr.BadJSON, http.StatusBadRequest)
			return nil
		}
		if !tripTruthy(body.Raw("expenseId")) {
			fail(w, apierr.MissingField, http.StatusBadRequest, Field{"field", "expenseId"})
			return nil
		}
		expenseID := tripRowID(body.Raw("expenseId"))
		check, err := store.AuthorRule(ctx, s.db, "expense", expenseID, id, caller)
		if err != nil {
			return err
		}
		if tripRefuseRow(w, check, "Expense") {
			return nil
		}
		var existing *store.Expense
		for i := range trip.Expenses {
			if tripIsString(body.Raw("expenseId"), trip.Expenses[i].ID) {
				existing = &trip.Expenses[i]
			}
		}
		if existing == nil {
			fail(w, apierr.NotFound, http.StatusNotFound)
			return nil
		}

		if body.Has("expectedVersion") && body.Raw("expectedVersion") != float64(trip.Version) {
			fail(w, apierr.EntryChanged, http.StatusConflict)
			return nil
		}
		newPaidBy := body.Raw("paidBy")
		if !tripTruthy(newPaidBy) {
			newPaidBy = existing.PaidBy
		}
		payer, _ := newPaidBy.(string)
		if trip.Member(payer) == nil || !tripIsString(newPaidBy, payer) {
			fail(w, apierr.InvalidMember, http.StatusBadRequest, Field{"field", "paidBy"})
			return nil
		}
		var parsedDate *int64
		if body.Has("date") {
			t, ok := tripDateTime(body.Raw("date"))
			if !ok {
				fail(w, apierr.InvalidDate, http.StatusBadRequest)
				return nil
			}
			parsedDate = &t
		}

		ids, ok, err := tripSplitIDs(w, trip, body.Raw("splitAmong"), existing.SplitAmong,
			body.Raw("splitShares"), tripObjectKeys(raw, "splitShares"))
		if err != nil || !ok {
			return err
		}

		newCurrency, ok := entryCurrency(w, body, existing.Currency)
		if !ok {
			return nil
		}
		newAmount := existing.Amount
		if body.Has("amount") {
			parsed, ok := parseEntryAmount(body.Raw("amount"))
			if body.Raw("amount") == existing.Amount {
				// Preserve the recorded price on legacy rows with extra decimals.
				parsed, ok = existing.Amount, true
			}
			if !ok {
				fail(w, apierr.AmountRange, http.StatusBadRequest)
				return nil
			}
			newAmount = parsed
		}

		// Re-priced only when the money itself moved: correcting a typo must
		// not reconvert a three-month-old expense at today's rate.
		newDate := existing.Date
		if parsedDate != nil {
			newDate = *parsedDate
		}
		moneyMoved := newAmount != existing.Amount || !tripIsString(newCurrency, existing.Currency) ||
			newDate != existing.Date
		newAmountBase := existing.AmountBase
		rateUsed := existing.RateAvailable
		exchange := existing.ExchangeRate
		if moneyMoved {
			conv, ok := s.tripConvert(ctx, newAmount, newCurrency, trip.Currency, newDate)
			if !ok {
				fail(w, apierr.RateUnavailable, http.StatusBadGateway, Field{"from", newCurrency}, Field{"to", trip.Currency})
				return nil
			}
			if newCurrency != trip.Currency {
				current, currentCaller, allowed := s.recheckEntry(w, r, trip, user.ID, append([]string{payer}, ids...)...)
				if !allowed {
					return nil
				}
				unchanged := false
				for _, e := range current.Expenses {
					if e.ID == existing.ID && reflect.DeepEqual(e, *existing) {
						unchanged = true
						break
					}
				}
				if !unchanged {
					fail(w, apierr.EntryChanged, http.StatusConflict)
					return nil
				}
				check, err := store.AuthorRule(ctx, s.db, "expense", expenseID, id, currentCaller)
				if err != nil || tripRefuseRow(w, check, "Expense") {
					return err
				}
			}
			if !usableConversion(w, body, conv) {
				return nil
			}
			newAmountBase, rateUsed = conv.Amount, conv.RateUsed
			rate := conv.Rate
			if rate <= 0 {
				rate = newAmount / conv.Amount
			}
			exchange = tripPtr(rate)
		}
		currency := newCurrency

		// description?.trim() || existing.description
		description := existing.Description
		switch d := body.Raw("description").(type) {
		case nil:
		case string:
			if t := jsstr.Trim(d); t != "" {
				description = t
			}
		default:
			return tripTypeError("description?.trim is not a function")
		}

		var shares map[string]float64
		if body.Has("splitShares") {
			if body.IsNull("splitShares") {
				return tripTypeError("Cannot convert undefined or null to object")
			}
			shares = tripShares(body.Raw("splitShares"))
		} else {
			shares = existing.SplitShares.Map()
		}

		category := existing.Category
		if tripIsCategory(body.Raw("category")) {
			category = body.Raw("category").(string)
		}
		in := store.ExpenseInput{
			Description:   description,
			Amount:        newAmount,
			Currency:      currency,
			AmountBase:    newAmountBase,
			PaidBy:        payer,
			SplitAmong:    ids,
			SplitShares:   shares,
			Category:      category,
			Date:          newDate,
			RateAvailable: rateUsed,
			Note:          existing.Note,
			Receipt:       existing.Receipt,
		}
		if note, ok := body.String("note"); ok {
			in.Note = nil
			if trimmed := jsstr.Trim(note); trimmed != "" {
				in.Note = tripPtr(jsstr.Slice(trimmed, 500))
			}
		}
		if body.Has("receipt") && body.IsNull("receipt") {
			in.Receipt = nil
		} else if name, ok := body.String("receipt"); ok && tripReceiptRE.MatchString(name) {
			in.Receipt = tripPtr(name)
		}
		if currency != trip.Currency && newAmountBase > 0 {
			in.ExchangeRate = exchange
		}

		in.SplitMode, _ = body.String("splitMode")
		if !body.Has("splitMode") && !body.Has("splitShares") && !body.Has("splitAmong") && !moneyMoved {
			in.SplitMode = existing.SplitMode
		}
		if !in.ValidSplit() {
			fail(w, apierr.BadJSON, http.StatusBadRequest)
			return nil
		}
		updated, err := store.UpdateExpense(ctx, s.db, id, expenseID, in)
		if err != nil {
			return err
		}
		if updated == nil {
			fail(w, apierr.SaveFailed, http.StatusInternalServerError)
			return nil
		}
		if existing.Receipt != nil && (updated.Receipt == nil || *updated.Receipt != *existing.Receipt) {
			s.releaseReceipt(ctx, id, existing.Receipt)
		}
		s.logTripActivity(ctx, id, user, "expenseEdited", tripPtr(updated.Description))
		writeJSON(w, http.StatusOK, updated)
		return nil
	})
}

// ─── DELETE /api/trips/{id}/expense ───────────────────────────────────

func (s *Server) deleteExpense(w http.ResponseWriter, r *http.Request) {
	tripBufferBody(r)
	r = s.auth.BeforeTripLock(r)
	defer s.lockTrips(true)()
	ctx := r.Context()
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
	if !tripTruthy(body.Raw("expenseId")) {
		fail(w, apierr.MissingField, http.StatusBadRequest, Field{"field", "expenseId"})
		return
	}
	expenseID := tripRowID(body.Raw("expenseId"))
	check, err := store.AuthorRule(ctx, s.db, "expense", expenseID, id,
		store.Caller{ID: authz.User.ID, IsOwner: authz.Level == store.AccessOwner})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if tripRefuseRow(w, check, "Expense") {
		return
	}

	// Looked up first: once the row is gone nothing points at the photo.
	trip, err := store.GetTrip(ctx, s.db, id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if trip != nil && body.Has("expectedVersion") && body.Raw("expectedVersion") != float64(trip.Version) {
		fail(w, apierr.EntryChanged, http.StatusConflict)
		return
	}
	var gone *store.Expense
	if trip != nil {
		for i := range trip.Expenses {
			if trip.Expenses[i].ID == expenseID {
				gone = &trip.Expenses[i]
			}
		}
	}
	removed, err := store.DeleteExpense(ctx, s.db, id, expenseID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !removed {
		fail(w, apierr.NotFound, http.StatusNotFound)
		return
	}
	var subject *string
	if gone != nil {
		subject = tripPtr(gone.Description)
	}
	s.logTripActivity(ctx, id, authz.User, "expenseDeleted", subject)
	if gone != nil {
		s.releaseReceipt(ctx, id, gone.Receipt)
	}
	writeJSON(w, http.StatusOK, orderedObject{{"success", true}})
}

// ─── POST /api/trips/{id}/payment ─────────────────────────────────────

func (s *Server) addPayment(w http.ResponseWriter, r *http.Request) {
	tripBufferBody(r)
	r = s.auth.BeforeTripLock(r)
	defer s.lockTrips(true)()
	ctx := r.Context()
	id := r.PathValue("id")
	authz, trip, ok := s.loadTripForWrite(w, r, id)
	if !ok {
		return
	}
	user := authz.User

	s.tripCaught(w, r, "POST /api/trips/[id]/payment", func() error {
		body, ok := jsonBody(r)
		if !ok {
			fail(w, apierr.BadJSON, http.StatusBadRequest)
			return nil
		}
		if s.replayEntry(w, r, trip, user.ID, body, true) {
			return nil
		}
		from, to, amount := body.Raw("from"), body.Raw("to"), body.Raw("amount")
		if !tripTruthy(from) || !tripTruthy(to) || !tripTruthy(amount) {
			writeJSON(w, http.StatusBadRequest, orderedObject{{"error", "Missing required fields: from, to, amount"}})
			return nil
		}
		fromID, _ := from.(string)
		if !tripIsString(from, fromID) || trip.Member(fromID) == nil {
			fail(w, apierr.InvalidMember, http.StatusBadRequest, Field{"field", "from"})
			return nil
		}
		toID, _ := to.(string)
		if !tripIsString(to, toID) || trip.Member(toID) == nil {
			fail(w, apierr.InvalidMember, http.StatusBadRequest, Field{"field", "to"})
			return nil
		}
		if fromID == toID {
			fail(w, apierr.SettleSelf, http.StatusBadRequest)
			return nil
		}

		parsedDate := db.NowMS()
		if body.Has("date") {
			t, ok := tripDateTime(body.Raw("date"))
			if !ok {
				fail(w, apierr.InvalidDate, http.StatusBadRequest)
				return nil
			}
			parsedDate = t
		}
		parsedAmount, ok := parseEntryAmount(amount)
		if !ok {
			fail(w, apierr.AmountRange, http.StatusBadRequest)
			return nil
		}

		// A settle-up can be handed over in any currency.
		payCurrency, ok := entryCurrency(w, body, trip.Currency)
		if !ok {
			return nil
		}
		conv, ok := s.tripConvert(ctx, parsedAmount, payCurrency, trip.Currency, parsedDate)
		if payCurrency != trip.Currency {
			current, _, allowed := s.recheckEntry(w, r, trip, user.ID, fromID, toID)
			if !allowed || s.replayEntry(w, r, current, user.ID, body, true) {
				return nil
			}
			trip = current
		}
		if !ok {
			fail(w, apierr.RateUnavailable, http.StatusBadGateway, Field{"from", payCurrency}, Field{"to", trip.Currency})
			return nil
		}
		if !usableConversion(w, body, conv) {
			return nil
		}
		in := store.PaymentInput{
			From: fromID, To: toID, Amount: parsedAmount, Currency: payCurrency, AmountBase: conv.Amount,
			RateAvailable: conv.RateUsed, Date: parsedDate, CreatedBy: user.ID,
		}
		if note, ok := body.String("note"); ok && jsstr.Trim(note) != "" {
			in.Note = tripPtr(jsstr.Slice(jsstr.Trim(note), 200))
		}
		if clientID, ok := body.String("clientId"); ok {
			in.ClientID = tripPtr(clientID)
		}
		in.ActorName = user.Name
		in.ExchangeRate = conv.Rate
		if body.Has("expectedVersion") || body.Has("method") {
			if !paymentRevision(w, trip, body) {
				return nil
			}
			method, note, valid := paymentFields(w, body, parsedAmount, parsedDate, nil)
			if !valid {
				return nil
			}
			if conv.Amount > store.PaymentLimit(trip, fromID, toID, "") {
				return handleSettlementError(w, store.ErrPaymentLimit)
			}
			in.ExpectedVersion = trip.Version
			in.Method = method
			in.Note = note
		}
		payment, err := store.AddPayment(ctx, s.db, id, in)
		if err != nil {
			return handleSettlementError(w, err)
		}
		if payment == nil {
			fail(w, apierr.SaveFailed, http.StatusInternalServerError)
			return nil
		}
		between := tripMemberName(trip, payment.From) + " → " + tripMemberName(trip, payment.To)
		s.logTripActivity(ctx, id, user, "paymentAdded", tripPtr(between))
		s.notifyTrip(ctx, id, user.ID, Notification{
			Action: "payment", Trip: trip.Name, Actor: tripActorName(user), Subject: between, URL: "/trip/" + id,
		})
		writeJSON(w, http.StatusOK, payment)
		return nil
	})
}

// tripMemberName is `trip.members.find((m) => m.id === id)?.name ?? "?"`.
func tripMemberName(trip *store.Trip, id string) string {
	if trip != nil {
		if m := trip.Member(id); m != nil {
			return m.Name
		}
	}
	return "?"
}

// ─── DELETE /api/trips/{id}/payment ───────────────────────────────────

func (s *Server) deletePayment(w http.ResponseWriter, r *http.Request) {
	tripBufferBody(r)
	r = s.auth.BeforeTripLock(r)
	defer s.lockTrips(true)()
	ctx := r.Context()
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
	if !tripTruthy(body.Raw("paymentId")) {
		fail(w, apierr.MissingField, http.StatusBadRequest, Field{"field", "paymentId"})
		return
	}
	paymentID := tripRowID(body.Raw("paymentId"))
	trip, err := store.GetTrip(ctx, s.db, id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if trip == nil || trip.PaymentByID(paymentID) == nil {
		fail(w, apierr.NotFound, 404)
		return
	}
	if body.Has("expectedVersion") && !paymentRevision(w, trip, body) {
		return
	}
	s.tripCaught(w, r, "DELETE /api/trips/[id]/payment", func() error {
		return s.revisePayment(ctx, w, r, trip, authz, body, "void", true)
	})
}
