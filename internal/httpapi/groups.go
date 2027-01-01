package httpapi

import (
	"net/http"
	"strconv"

	"github.com/Ulzuhan/tabup/internal/apierr"
	"github.com/Ulzuhan/tabup/internal/store"
)

func (s *Server) groups(w http.ResponseWriter, r *http.Request) {
	r = s.auth.BeforeTripLock(r)
	defer s.lockTrips(false)()
	s.tripCaught(w, r, "GET /api/groups", func() error {
		user, ok := s.currentUser(w, r)
		if !ok {
			return nil
		}
		if expected := r.Header.Get("X-TabUp-Account"); user == nil || (expected != "" && expected != user.ID) {
			fail(w, apierr.SigninRequired, http.StatusUnauthorized)
			return nil
		}
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-TabUp-Account", user.ID)
		if r.URL.Query().Has("before") {
			cursor, ok := store.ParseActivityCursor(r.URL.Query().Get("before"))
			if !ok {
				fail(w, apierr.BadJSON, http.StatusBadRequest)
				return nil
			}
			page, err := store.ReadGroupActivity(r.Context(), s.db, user.ID, cursor, 30)
			if err != nil {
				return err
			}
			writeJSON(w, http.StatusOK, page)
			return nil
		}
		if s.unchanged(w, r, user.ID, "", user.Plan+":"+strconv.Itoa(s.cfg.FreeTripLimit)) {
			return nil
		}
		overview, err := store.LoadGroupOverview(r.Context(), s.db, user.ID)
		if err != nil {
			return err
		}
		var limit *int
		if user.Plan == "free" && s.cfg.FreeTripLimit > 0 {
			limit = &s.cfg.FreeTripLimit
		}
		writeJSON(w, http.StatusOK, struct {
			store.GroupOverview
			TripLimit *int `json:"tripLimit"`
		}{overview, limit})
		return nil
	})
}

// Change only supplied keys. A retry is an assignment, not a toggle. Archiving
// removes a pin and has no effect on access, quota, money or shared activity.
func setPreferences(p *store.GroupPreferences, body Body) bool {
	for key, v := range body {
		switch key {
		case "cover":
			cover, ok := v.(string)
			if !ok || !store.ValidCover(cover) {
				return false
			}
			p.Cover = cover
		case "pinned":
			pinned, ok := v.(bool)
			if !ok {
				return false
			}
			p.Pinned = pinned
		case "archived":
			archived, ok := v.(bool)
			if !ok {
				return false
			}
			p.Archived = archived
		default:
			return false
		}
	}
	if p.Archived {
		if body.Has("pinned") && p.Pinned {
			return false
		}
		p.Pinned = false
	}
	return len(body) > 0
}

func (s *Server) groupPreferences(w http.ResponseWriter, r *http.Request) {
	tripBufferBody(r)
	r = s.auth.BeforeTripLock(r)
	defer s.lockTrips(true)()
	s.tripCaught(w, r, "PATCH /api/trips/[id]/preferences", func() error {
		id := r.PathValue("id")
		reader, ok := s.authorizeTrip(w, r, id, NeedRead)
		if !ok {
			return nil
		}
		if expected := r.Header.Get("X-TabUp-Account"); expected != "" && expected != reader.User.ID {
			fail(w, apierr.SigninRequired, http.StatusUnauthorized)
			return nil
		}
		pref, err := store.GroupPreference(r.Context(), s.db, reader.User.ID, id)
		if err != nil {
			return err
		}
		if pref == nil {
			pref = &store.GroupPreferences{}
		}
		body, ok := jsonBody(r)
		if !ok || !setPreferences(pref, body) {
			fail(w, apierr.BadJSON, http.StatusBadRequest)
			return nil
		}
		if err := store.SaveGroupPreferences(r.Context(), s.db, reader.User.ID, id, *pref); err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, pref)
		return nil
	})
}
