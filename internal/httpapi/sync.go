package httpapi

import (
	"net/http"
	"strings"

	"github.com/Ulzuhan/tabup/internal/store"
)

// Validate authorization before this check on every request. A bodyless
// response is meaningful only to a client already holding that exact view.
func (s *Server) unchanged(w http.ResponseWriter, r *http.Request, account, trip, scope string) bool {
	w.Header().Set("X-TabUp-Account", account)
	w.Header().Set("Cache-Control", "private, no-store")
	// A removed entry can no longer supply an author receipt. Let a
	// retry distinguish it from an unsent draft, even in a closed group.
	// Only check an opaque key on a fresh, already-authorized group read.
	if trip != "" && r.Header.Get("X-TabUp-Fresh") == "1" && r.Header.Get("X-TabUp-Account") == account {
		kind, key, found := strings.Cut(r.Header.Get("X-TabUp-Pending"), ":")
		if found && key != "" && len(key) <= 64 {
			var retired bool
			var err error
			switch kind {
			case "expense":
				retired, err = store.RetiredExpense(r.Context(), s.db, trip, key)
			case "payment":
				retired, err = store.VoidedClient(r.Context(), s.db, trip, key)
			}
			if err != nil {
				s.internalError(w, r, err)
				return true
			}
			if retired {
				w.Header().Set("X-TabUp-Retired", "1")
			}
		}
	}
	known := r.Header.Get("X-TabUp-Revision")
	if known == "" {
		return false
	}
	rev, err := store.Revision(r.Context(), s.db, account, trip, scope)
	if err != nil {
		s.internalError(w, r, err)
		return true
	}
	w.Header().Set("X-TabUp-Revision", rev)
	if known != rev {
		return false
	}
	w.WriteHeader(http.StatusNoContent)
	return true
}
