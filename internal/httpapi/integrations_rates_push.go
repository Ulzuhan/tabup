package httpapi

import (
	"net/http"
	"time"

	"github.com/Ulzuhan/tabup/internal/apierr"
	"github.com/Ulzuhan/tabup/internal/auth"
	"github.com/Ulzuhan/tabup/internal/push"
)

// integrationsUser answers 401 signin_required for a request without a session.
// ok=false means the response is written.
func (s *Server) integrationsUser(w http.ResponseWriter, r *http.Request) (*auth.User, bool) {
	user, ok := s.currentUser(w, r)
	if !ok {
		return nil, false
	}
	if user == nil {
		fail(w, apierr.SigninRequired, http.StatusUnauthorized)
		return nil, false
	}
	return user, true
}

// ratesBody is the body of GET /api/rates.
type ratesBody struct {
	Base      string             `json:"base"`
	Rates     map[string]float64 `json:"rates"`
	FetchedAt int64              `json:"fetchedAt"`
	Exact     bool               `json:"exact"`
}

// GET /api/rates (src/app/api/rates/route.ts): what this instance believes
// today, behind a session because it makes the server reach out to the
// internet on request.
func (s *Server) rates(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.integrationsUser(w, r); !ok {
		return
	}
	if s.integrations.rates == nil {
		fail(w, apierr.RateUnavailable, http.StatusServiceUnavailable)
		return
	}
	day := r.URL.Query().Get("day")
	if day != "" {
		if _, err := time.Parse("2006-01-02", day); err != nil {
			fail(w, apierr.InvalidDate, http.StatusBadRequest)
			return
		}
	}
	table := s.integrations.rates.TableFor(r.Context(), day)
	if table == nil {
		fail(w, apierr.RateUnavailable, http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, ratesBody{Base: "EUR", Rates: table.Rates, FetchedAt: table.FetchedAt, Exact: table.Exact})
}

// GET /api/push (src/app/api/push/route.ts): the key a browser subscribes
// with, and whether this server still has the browser's endpoint.
func (s *Server) pushStatus(w http.ResponseWriter, r *http.Request) {
	user, ok := s.integrationsUser(w, r)
	if !ok {
		return
	}
	key, err := s.integrations.push.PublicKey(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	subscribed := false
	if endpoint := r.URL.Query().Get("endpoint"); endpoint != "" {
		if subscribed, err = s.integrations.push.IsSubscribed(r.Context(), user.ID, endpoint); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, struct {
		PublicKey  string `json:"publicKey"`
		Subscribed bool   `json:"subscribed"`
	}{key, subscribed})
}

type pushSubscribedBody struct {
	Subscribed bool `json:"subscribed"`
}

// POST /api/push: remembers this browser for the signed-in account. The
// endpoint is checked here because it is the one part of the request that
// becomes an outgoing call from this server.
func (s *Server) pushSubscribe(w http.ResponseWriter, r *http.Request) {
	user, ok := s.integrationsUser(w, r)
	if !ok {
		return
	}
	body, ok := jsonBody(r)
	if !ok {
		fail(w, apierr.BadJSON, http.StatusBadRequest)
		return
	}
	sub, _ := body["subscription"].(map[string]any)
	keys, _ := sub["keys"].(map[string]any)
	endpoint, okEndpoint := sub["endpoint"].(string)
	p256dh, okP256dh := keys["p256dh"].(string)
	authKey, okAuth := keys["auth"].(string)
	if !okEndpoint || !okP256dh || !okAuth {
		fail(w, apierr.NotASubscription, http.StatusBadRequest)
		return
	}
	if push.EndpointProblem(endpoint) != "" {
		fail(w, apierr.BadPushEndpoint, http.StatusBadRequest)
		return
	}
	if err := s.integrations.push.Save(r.Context(), user.ID, endpoint, p256dh, authKey); err != nil {
		s.logError(r, "POST /api/push", err)
		fail(w, apierr.SaveFailed, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, pushSubscribedBody{true})
}

// DELETE /api/push: forgets one browser, only if it is the caller's (an
// endpoint in a body is a claim about a browser, not proof of holding it).
func (s *Server) pushUnsubscribe(w http.ResponseWriter, r *http.Request) {
	user, ok := s.integrationsUser(w, r)
	if !ok {
		return
	}
	body, ok := jsonBody(r)
	if !ok {
		fail(w, apierr.BadJSON, http.StatusBadRequest)
		return
	}
	if endpoint, ok := body.String("endpoint"); ok {
		if err := s.integrations.push.Remove(r.Context(), endpoint, user.ID); err != nil {
			// Node's catch-all for this route answered bad_json.
			fail(w, apierr.BadJSON, http.StatusBadRequest)
			return
		}
	}
	writeJSON(w, http.StatusOK, pushSubscribedBody{false})
}
