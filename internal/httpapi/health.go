package httpapi

import (
	"net/http"
)

// healthz is src/app/healthz/route.ts: 200 only when the database answers a
// query. No session is read and nothing about anybody is returned. It is
// what the container's health check (`tabup health`) and the CD probes ask.
func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var ok int
	if err := s.db.QueryRowContext(r.Context(), "SELECT 1 AS ok").Scan(&ok); err != nil || ok != 1 {
		writeJSON(w, http.StatusServiceUnavailable, map[string]bool{"ok": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// apiNotFound is src/app/api/[...slug]/route.ts: any /api path no route
// claims. Note the body: `{"error":"not_found"}`, without a code — it is not
// a fail() refusal.
func (s *Server) apiNotFound(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
}

// notImplemented is what every stub answers until its domain replaces it.
func notImplemented(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusNotImplemented, orderedObject{
		{"error", "not implemented"}, {"code", "not_implemented"},
	})
}
