package httpapi

import (
	"fmt"
	"net/http"

	"github.com/Ulzuhan/tabup/internal/apierr"
	"github.com/Ulzuhan/tabup/internal/auth"
	"github.com/Ulzuhan/tabup/internal/db"
	"github.com/Ulzuhan/tabup/internal/jsval"
	"github.com/Ulzuhan/tabup/internal/recurring"
)

// Recurring expenses (src/app/api/recurring/route.ts): one person's standing
// costs, account-only, every query scoped by the caller's id.

func (s *Server) recurringUser(w http.ResponseWriter, r *http.Request) (*auth.User, bool) {
	user, ok := s.integrationsUser(w, r)
	if !ok {
		return nil, false
	}
	if expected := r.Header.Get("X-TabUp-Account"); expected != "" && expected != user.ID {
		fail(w, apierr.SigninRequired, http.StatusUnauthorized)
		return nil, false
	}
	w.Header().Set("X-TabUp-Account", user.ID)
	w.Header().Set("Cache-Control", "private, no-store")
	return user, true
}

func (s *Server) pauseRecurring(w http.ResponseWriter, r *http.Request) {
	user, ok := s.recurringUser(w, r)
	if !ok {
		return
	}
	body, valid := jsonBody(r)
	paused, ok := body.Bool("paused")
	if !valid || !ok || len(body) != 1 {
		fail(w, apierr.BadJSON, http.StatusBadRequest)
		return
	}
	found, err := recurring.SetPaused(r.Context(), s.db, user.ID, r.PathValue("id"), paused)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !found {
		fail(w, apierr.NotFound, http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, recurringSuccessBody{true})
}

// parseRecurringBody is parseBody(): the validation, then the conversion to
// euros, which are the declared base of these (the monthly total is
// labelled in euros), converted once at today's rate and stored.
func (s *Server) parseRecurringBody(r *http.Request, body Body) (recurring.Input, apierr.Code) {
	in, code := recurring.Parse(body, db.NowMS())
	if code != "" {
		return in, code
	}
	if in.Currency != "EUR" {
		c, err := s.deps.Rates.Convert(r.Context(), in.Amount, in.Currency, "EUR", 0)
		if err != nil {
			return in, apierr.RateUnavailable
		}
		in.AmountBase = c.Amount
	}
	return in, ""
}

// GET /api/recurring
func (s *Server) listRecurring(w http.ResponseWriter, r *http.Request) {
	user, ok := s.recurringUser(w, r)
	if !ok {
		return
	}
	items, err := recurring.List(r.Context(), s.db, user.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Items []recurring.Item `json:"items"`
	}{items})
}

// POST /api/recurring
func (s *Server) addRecurring(w http.ResponseWriter, r *http.Request) {
	user, ok := s.recurringUser(w, r)
	if !ok {
		return
	}
	body, ok := jsonBody(r)
	if !ok {
		fail(w, apierr.BadJSON, http.StatusBadRequest)
		return
	}
	in, code := s.parseRecurringBody(r, body)
	if code != "" {
		fail(w, code, http.StatusBadRequest)
		return
	}
	created, err := recurring.Add(r.Context(), s.db, user.ID, in)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if created == nil {
		fail(w, apierr.SaveFailed, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, created)
}

type recurringSuccessBody struct {
	Success bool `json:"success"`
}

// PATCH /api/recurring: every field restated, re-priced only when the money
// itself moved (renaming a subscription must not re-value it at today's
// rate).
func (s *Server) updateRecurring(w http.ResponseWriter, r *http.Request) {
	user, ok := s.recurringUser(w, r)
	if !ok {
		return
	}
	body, ok := jsonBody(r)
	if !ok {
		fail(w, apierr.BadJSON, http.StatusBadRequest)
		return
	}
	id, _ := body.String("id")
	if id == "" {
		fail(w, apierr.MissingField, http.StatusBadRequest, Field{"field", "id"})
		return
	}
	in, code := s.parseRecurringBody(r, body)
	if code != "" {
		fail(w, code, http.StatusBadRequest)
		return
	}
	items, err := recurring.List(r.Context(), s.db, user.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	for _, existing := range items {
		if existing.ID == id {
			if existing.Amount == in.Amount && existing.Currency == in.Currency {
				in.AmountBase = existing.AmountBase
			}
			break
		}
	}
	updated, err := recurring.Update(r.Context(), s.db, user.ID, id, in)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !updated {
		fail(w, apierr.NotFound, http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, recurringSuccessBody{true})
}

// DELETE /api/recurring
func (s *Server) deleteRecurring(w http.ResponseWriter, r *http.Request) {
	user, ok := s.recurringUser(w, r)
	if !ok {
		return
	}
	body, ok := jsonBody(r)
	if !ok {
		fail(w, apierr.BadJSON, http.StatusBadRequest)
		return
	}
	id := body.Raw("id")
	if !jsval.Truthy(id) {
		fail(w, apierr.MissingField, http.StatusBadRequest, Field{"field", "id"})
		return
	}
	// The id is bound as it came. A string or a number is a value SQLite
	// compares; anything else is something better-sqlite3 refused to bind,
	// an exception Node never caught.
	switch id.(type) {
	case string, float64:
	default:
		s.internalError(w, r, fmt.Errorf("SQLite3 can only bind numbers, strings, bigints, buffers, and null"))
		return
	}
	removed, err := recurring.Delete(r.Context(), s.db, user.ID, id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !removed {
		fail(w, apierr.NotFound, http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, recurringSuccessBody{true})
}

// GET /api/recurring/export: the list as a spreadsheet, with both the
// charged amount and its monthly equivalent (what leaves the account on a
// given day, and what the thing really costs to keep).
func (s *Server) exportRecurring(w http.ResponseWriter, r *http.Request) {
	user, ok := s.recurringUser(w, r)
	if !ok {
		return
	}
	items, err := recurring.List(r.Context(), s.db, user.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	csv, err := recurring.CSV(items, db.NowMS())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Content-Disposition", `attachment; filename="recurring.csv"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(csv))
}
