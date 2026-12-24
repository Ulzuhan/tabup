package httpapi

import (
	"context"
	"errors"
	"math"
	"net/http"
	"time"

	"github.com/Ulzuhan/tabup/internal/apierr"
	"github.com/Ulzuhan/tabup/internal/jsstr"
	"github.com/Ulzuhan/tabup/internal/rates"
	"github.com/Ulzuhan/tabup/internal/store"
)

func settlementError(w http.ResponseWriter, code, text string, status int) {
	writeJSON(w, status, orderedObject{{"error", text}, {"code", code}})
}
func closedError(w http.ResponseWriter) {
	settlementError(w, "group_closed", "Reopen the group before making changes.", http.StatusConflict)
}
func handleSettlementError(w http.ResponseWriter, err error) error {
	switch {
	case errors.Is(err, store.ErrPaymentLimit):
		settlementError(w, "payment_limit", "Check the direction and outstanding balance.", http.StatusConflict)
	case errors.Is(err, store.ErrStillOwed):
		settlementError(w, "balance_outstanding", "Every participant must have a zero balance.", http.StatusConflict)
	case errors.Is(err, store.ErrSettlementChanged):
		fail(w, apierr.EntryChanged, http.StatusConflict)
	default:
		return err
	}
	return nil
}

// Check visibility first. A private group must not reveal its closed state
// to someone who cannot read it. Personal dashboard preferences remain editable.
func (s *Server) authorizeOpenTrip(w http.ResponseWriter, r *http.Request, id string, need Need) (*Authorized, bool) {
	auth, ok := s.authorizeTrip(w, r, id, need)
	if !ok {
		return nil, false
	}
	at, err := store.ClosedAt(r.Context(), s.db, id)
	if err != nil {
		s.internalError(w, r, err)
		return nil, false
	}
	if at != 0 {
		closedError(w)
		return nil, false
	}
	return auth, true
}

func paymentRevision(w http.ResponseWriter, t *store.Trip, b Body) bool {
	if b.Raw("expectedVersion") != float64(t.Version) {
		fail(w, apierr.EntryChanged, http.StatusConflict)
		return false
	}
	return true
}
func paymentFields(w http.ResponseWriter, b Body, amount float64, date int64, old *store.Payment) (string, *string, bool) {
	method, _ := b.String("method")
	if method != "bank" && method != "cash" && method != "otherMethod" && !(old != nil && method == "" && old.Method == "") {
		fail(w, apierr.BadJSON, 400)
		return "", nil, false
	}
	text, isString := b.String("note")
	if (b.Has("note") && !isString) || jsstr.Len(jsstr.Trim(text)) > 240 {
		fail(w, apierr.BadJSON, 400)
		return "", nil, false
	}
	var note *string
	if n := jsstr.Trim(text); n != "" {
		note = &n
	}
	value, ok := b.Number("amount")
	if !ok || value != amount {
		fail(w, apierr.AmountRange, 400)
		return "", nil, false
	}
	offset, _ := b.Number("offset")
	if math.Abs(offset) > 14*60 {
		fail(w, apierr.InvalidDate, 400)
		return "", nil, false
	}
	today := time.Now().UTC().Add(time.Duration(offset) * time.Minute).Format(time.DateOnly)
	day := time.UnixMilli(date).UTC()
	if (old == nil || date != old.Date) && (day.Year() < 1900 || day.Year() > 9999 || day.Format(time.DateOnly) > today) {
		fail(w, apierr.InvalidDate, 400)
		return "", nil, false
	}
	return method, note, true
}
func paymentReason(body Body, event *store.SettlementEvent) bool {
	event.Reason, _ = body.String("reason")
	switch event.Reason {
	case "amountMistake", "personMistake", "detailsMistake", "duplicatePayment", "notPaid":
		return true
	case "otherReason":
		text, _ := body.String("detail")
		event.Detail = jsstr.Trim(text)
		return event.Detail != "" && jsstr.Len(event.Detail) <= 160
	}
	return false
}

// PATCH the shared ledger under its existing version and lock. A correction
// never goes through the create route, including on older servers.
func (s *Server) settlementAction(ctx context.Context, w http.ResponseWriter, r *http.Request, t *store.Trip, a *Authorized, b Body) error {
	action, _ := b.String("settlement")
	switch action {
	case "closeGroup", "reopen":
		if a.Level != store.AccessOwner {
			fail(w, apierr.OwnerOnly, 403)
			return nil
		}
		if !paymentRevision(w, t, b) {
			return nil
		}
		n, _ := b.Number("pendingInvites")
		if n < 0 || n > 1e9 || math.Trunc(n) != n {
			fail(w, apierr.BadJSON, 400)
			return nil
		}
		if err := store.ChangeStage(ctx, s.db, t, *tripActor(a.User), action == "closeGroup", int(n)); err != nil {
			return handleSettlementError(w, err)
		}
		event := "groupClosed"
		if action == "reopen" {
			event = "groupReopened"
		}
		s.logTripActivity(ctx, t.ID, a.User, event, nil)
		writeJSON(w, 200, orderedObject{{"success", true}, {"version", t.Version + 1}})
		return nil
	case "correct", "void":
		if t.ClosedAt != 0 {
			closedError(w)
			return nil
		}
		if !paymentRevision(w, t, b) {
			return nil
		}
		return s.revisePayment(ctx, w, r, t, a, b, action, false)
	default:
		fail(w, apierr.BadJSON, 400)
		return nil
	}
}

func (s *Server) revisePayment(ctx context.Context, w http.ResponseWriter, r *http.Request, t *store.Trip, a *Authorized, b Body, action string, legacy bool) error {
	id, _ := b.String("paymentId")
	old := t.PaymentByID(id)
	if old == nil {
		fail(w, apierr.NotFound, 404)
		return nil
	}
	check, err := store.AuthorRule(ctx, s.db, "payment", id, t.ID, store.Caller{ID: a.User.ID, IsOwner: a.Level == store.AccessOwner})
	if err != nil {
		return err
	}
	if check != store.AuthorOK {
		fail(w, apierr.AuthorOnly, 403)
		return nil
	}
	if err := store.AttachHistory(ctx, s.db, t); err != nil {
		return err
	}
	e := store.SettlementEvent{Action: action, Value: old}
	if !legacy && !paymentReason(b, &e) {
		fail(w, apierr.BadJSON, 400)
		return nil
	}
	if action == "correct" {
		from, _ := b.String("from")
		to, _ := b.String("to")
		if from == to {
			fail(w, apierr.SettleSelf, 400)
			return nil
		}
		if t.Member(from) == nil || t.Member(to) == nil {
			fail(w, apierr.InvalidMember, 400)
			return nil
		}
		amount, ok := parseEntryAmount(b.Raw("amount"))
		if !ok {
			fail(w, apierr.AmountRange, 400)
			return nil
		}
		currency, ok := entryCurrency(w, b, t.Currency)
		if !ok {
			return nil
		}
		date, ok := tripDateTime(b.Raw("date"))
		if !ok {
			fail(w, apierr.InvalidDate, 400)
			return nil
		}
		method, note, ok := paymentFields(w, b, amount, date, old)
		if !ok {
			return nil
		}
		var conv Conversion
		switch {
		case currency == old.Currency && amount == old.Amount:
			conv = Conversion{Amount: old.AmountBase, Rate: old.ExchangeRate, RateUsed: old.RateAvailable}
		case currency == old.Currency && old.ExchangeRate > 0:
			conv = Conversion{Amount: rates.AtRecordedRate(amount, old.ExchangeRate), Rate: old.ExchangeRate, RateUsed: old.RateAvailable}
		default:
			conv, ok = s.tripConvert(ctx, amount, currency, t.Currency, date)
			if currency != t.Currency {
				latest, _, permitted := s.recheckEntry(w, r, t, a.User.ID, from, to)
				if !permitted || !paymentRevision(w, latest, b) {
					return nil
				}
			}
			if !ok {
				fail(w, apierr.RateUnavailable, 502, Field{"from", currency}, Field{"to", t.Currency})
				return nil
			}
		}
		if !usableConversion(w, b, conv) {
			return nil
		}
		p := &store.Payment{ID: id, From: from, To: to, Amount: amount, Currency: currency, AmountBase: conv.Amount, RateAvailable: conv.RateUsed, ExchangeRate: conv.Rate, Method: method, Date: date, Note: note}
		if from == old.From && to == old.To && date == old.Date && currency == old.Currency && amount == old.Amount && method == old.Method && sameNotes(note, old.Note) {
			fail(w, apierr.BadJSON, 400)
			return nil
		}
		e.Value = p
	}
	if err := store.RevisePayment(ctx, s.db, t, *tripActor(a.User), e); err != nil {
		return handleSettlementError(w, err)
	}
	p := e.Value
	event := "paymentCorrected"
	if action == "void" {
		event = "paymentDeleted"
	}
	s.logTripActivity(ctx, t.ID, a.User, event, tripPtr(tripMemberName(t, p.From)+" → "+tripMemberName(t, p.To)))
	if legacy {
		writeJSON(w, 200, orderedObject{{"success", true}})
	} else {
		writeJSON(w, 200, orderedObject{{"success", true}, {"version", t.Version + 1}, {"id", p.ID}})
	}
	return nil
}

func sameNotes(a, b *string) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}
