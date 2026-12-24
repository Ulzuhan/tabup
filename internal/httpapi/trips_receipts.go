package httpapi

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/Ulzuhan/tabup/internal/apierr"
	"github.com/Ulzuhan/tabup/internal/jsstr"
	"github.com/Ulzuhan/tabup/internal/model"
	"github.com/Ulzuhan/tabup/internal/rates"
	"github.com/Ulzuhan/tabup/internal/store"
)

// New amounts use the two decimal places supported by TabUp. A decimal
// separator at the start is useful on phone keypads. Never parse a prefix.
var entryAmount = regexp.MustCompile(`^(?:[0-9]+(?:[.,][0-9]{1,})?|[.,][0-9]{1,})$`)

func parseEntryAmount(raw any) (float64, bool) {
	if text, ok := raw.(string); ok && !entryAmount.MatchString(strings.TrimSpace(text)) {
		return 0, false
	}
	n, ok := tripParseAmount(raw)
	if !ok {
		return 0, false
	}
	// Legacy clients may send more than two digits. Normalise the source first.
	n = rates.RoundAmount(n)
	return n, n >= 0.01
}

func entryCurrency(w http.ResponseWriter, body Body, fallback string) (string, bool) {
	if !body.Has("currency") {
		return fallback, true
	}
	code, ok := body.String("currency")
	if !ok {
		fail(w, apierr.RateUnavailable, http.StatusBadGateway, Field{"from", body.Raw("currency")}, Field{"to", fallback})
		return "", false
	}
	if !model.IsCurrency(code) {
		fail(w, apierr.InvalidCurrency, http.StatusBadRequest)
		return "", false
	}
	return code, true
}

func usableConversion(w http.ResponseWriter, body Body, c Conversion) bool {
	if c.Amount <= 0 {
		fail(w, apierr.TooSmall, http.StatusBadRequest)
		return false
	}
	if !jsstr.IsFinite(c.Amount) || c.Amount*100 > 9007199254740991 {
		fail(w, apierr.AmountRange, http.StatusBadRequest)
		return false
	}
	// An online preview can get stale while a form is open. Never charge a
	// different base amount silently. Offline clients can omit this field.
	if body.Has("expectedBase") && body.Raw("expectedBase") != c.Amount {
		fail(w, apierr.EntryChanged, http.StatusConflict)
		return false
	}
	return true
}

// Reserve a key for one author's intent. A retry after a lost response must
// return the original row even if the rates provider is now unavailable.
// A second check after a network call closes the gap while the lock was free.
func (s *Server) replayEntry(w http.ResponseWriter, r *http.Request, trip *store.Trip, user string, body Body, payment bool) bool {
	if !body.Has("clientId") {
		return false
	}
	key, ok := body.String("clientId")
	if !ok || strings.TrimSpace(key) == "" || jsstr.Len(key) > 64 {
		fail(w, apierr.MissingField, http.StatusBadRequest, Field{"field", "clientId"})
		return true
	}
	row, author, err := store.ClientWrite(r.Context(), s.db, trip.ID, key, payment)
	if err != nil {
		s.internalError(w, r, err)
		return true
	}
	if row == "" {
		if !payment {
			retired, err := store.RetiredExpense(r.Context(), s.db, trip.ID, key)
			if err != nil {
				s.internalError(w, r, err)
				return true
			}
			if retired {
				fail(w, apierr.EntryChanged, http.StatusConflict, Field{"retired", true})
				return true
			}
		}
		if payment {
			retired, err := store.VoidedClient(r.Context(), s.db, trip.ID, key)
			if err != nil {
				s.internalError(w, r, err)
				return true
			}
			if retired {
				fail(w, apierr.EntryChanged, http.StatusConflict, Field{"retired", true})
				return true
			}
		}
		return false
	}
	if author == user {
		if payment {
			if err := store.AttachHistory(r.Context(), s.db, trip); err != nil {
				s.internalError(w, r, err)
				return true
			}
			for _, p := range trip.Payments {
				if p.ID == row {
					writeJSON(w, http.StatusOK, p)
					return true
				}
			}
		} else {
			for _, e := range trip.Expenses {
				if e.ID == row {
					writeJSON(w, http.StatusOK, e)
					return true
				}
			}
		}
	}
	fail(w, apierr.EntryChanged, http.StatusConflict)
	return true
}

// tripConvert can release the write lock. The account, its permissions and
// the participants have to be checked again, including a member removed
// without any financial history while this conversion was in flight.
func (s *Server) recheckEntry(w http.ResponseWriter, r *http.Request, before *store.Trip, user string, members ...string) (*store.Trip, store.Caller, bool) {
	auth, after, ok := s.loadTripForWrite(w, r, before.ID)
	if !ok {
		return nil, store.Caller{}, false
	}
	if auth.User.ID != user || after.Currency != before.Currency {
		fail(w, apierr.EntryChanged, http.StatusConflict)
		return nil, store.Caller{}, false
	}
	for _, m := range members {
		if after.Member(m) == nil {
			fail(w, apierr.InvalidMember, http.StatusBadRequest)
			return nil, store.Caller{}, false
		}
	}
	return after, store.Caller{ID: auth.User.ID, IsOwner: auth.Level == store.AccessOwner}, true
}
