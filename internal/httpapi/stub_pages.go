package httpapi

// Owned by the web work: every page Go renders (html/template), the static
// files of the Vite build and of public/ (sw.js, icons, og.jpg), robots.txt,
// sitemap.xml, manifest.webmanifest and the not-found page.
//
// The middleware already sets the security headers and the CSP for these
// paths; Nonce(r) is the nonce every inline <script> must carry. Pages are
// routed for GET (HEAD follows) and POST, as Next rendered a page for both.
//
// Until then, every page answers a minimal HTML document with the landmarks
// the API suite looks for (<html lang>, <main>, <h1>), so suites that only
// exercise the API can run against this binary.

import (
	"html/template"
	"net/http"
)

// pagesState is the web domain's state on the Server.
type pagesState struct{}

// initPages runs once in New, before any route is served.
func (s *Server) initPages() error { return nil }

// GET /
func (s *Server) pageHome(w http.ResponseWriter, r *http.Request) { s.stubPage(w, r, "TabUp") }

// GET /login
func (s *Server) pageLogin(w http.ResponseWriter, r *http.Request) { s.stubPage(w, r, "Sign in") }

// GET /settings
func (s *Server) pageSettings(w http.ResponseWriter, r *http.Request) { s.stubPage(w, r, "Settings") }

// GET /admin (a real 404 for anybody who is not the admin)
func (s *Server) pageAdmin(w http.ResponseWriter, r *http.Request) { s.stubPage(w, r, "Admin") }

// GET /recurring
func (s *Server) pageRecurring(w http.ResponseWriter, r *http.Request) {
	s.stubPage(w, r, "Recurring")
}

// GET /trip/{id}
func (s *Server) pageTrip(w http.ResponseWriter, r *http.Request) { s.stubPage(w, r, "Trip") }

// GET /trip/{id}/print
func (s *Server) pageTripPrint(w http.ResponseWriter, r *http.Request) { s.stubPage(w, r, "Print") }

// GET /join/{token} (names the trip and the seat; deps.Invites.Read)
func (s *Server) pageJoin(w http.ResponseWriter, r *http.Request) { s.stubPage(w, r, "Join") }

// GET /reset/{token} (auth.ReadPasswordReset)
func (s *Server) pageReset(w http.ResponseWriter, r *http.Request) { s.stubPage(w, r, "Reset") }

// GET /robots.txt
func (s *Server) robotsTxt(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// GET /sitemap.xml
func (s *Server) sitemapXML(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// GET /manifest.webmanifest
func (s *Server) manifest(w http.ResponseWriter, r *http.Request) { notImplemented(w, r) }

// staticOrNotFound serves a built or public/ file, or the HTML not-found page
// (404). It is the catch-all of every path no route claims, so it must never
// answer 200 for an unknown path.
func (s *Server) staticOrNotFound(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	_ = stubTemplate.Execute(w, stubData{Title: "Not found", Nonce: Nonce(r)})
}

type stubData struct {
	Title string
	Nonce string
}

var stubTemplate = template.Must(template.New("stub").Parse(`<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><title>{{.Title}} · TabUp</title></head>
<body><main><h1>{{.Title}}</h1><p>This page is not ported yet.</p></main></body></html>
`))

func (s *Server) stubPage(w http.ResponseWriter, r *http.Request, title string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-cache, no-store, max-age=0, must-revalidate")
	_ = stubTemplate.Execute(w, stubData{Title: title, Nonce: Nonce(r)})
}
