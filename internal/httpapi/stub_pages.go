package httpapi

// The web domain: every page, the static files of the Vite build and of
// public/ (sw.js, icons, og.jpg), robots.txt, sitemap.xml, the web app
// manifest and the not-found page.
//
// Every page is an explicit route; there is no SPA fallback, so an unknown
// path is a real 404. Go writes the document of every page (pages_render.go):
// the language and the theme from their cookies, the session, and what the
// page needs in data-* attributes on #app. The pages that matter without
// JavaScript — the landing, the invitation, the not-found page — come out
// whole; the rest is the frame and the landmarks, and React draws the page.
//
// The middleware already sets the security headers and the CSP; Nonce(r) is
// on the one <script> each document has. Pages answer GET (HEAD follows) and
// POST, as Next rendered a page for both.

import (
	"html/template"
	"net/http"

	"github.com/Ulzuhan/tabup/internal/store"
	"github.com/Ulzuhan/tabup/internal/web"
)

// pagesState is the web domain's state on the Server.
type pagesState struct {
	assets    web.Assets
	templates *template.Template
	messages  map[string]web.Catalog
	static    http.Handler
}

// initPages runs once in New, before any route is served.
func (s *Server) initPages() error {
	assets, err := web.LoadAssets()
	if err != nil {
		return err
	}
	if assets.Script == "" {
		s.logger.Printf("[tabup] no interface embedded (built without `npm run build`): pages carry no scripts or styles")
	}
	tmpl, err := web.Templates()
	if err != nil {
		return err
	}
	messages, err := web.Messages()
	if err != nil {
		return err
	}
	s.pages = pagesState{assets: assets, templates: tmpl, messages: messages, static: web.Static()}
	return nil
}

// GET / — decided here: a stranger gets the landing, whole and without
// JavaScript; somebody signed in, their groups. `?sso=1` comes from the other
// KaiCorp tools: straight into the provider's sign-in, or just drop the query
// when there is already a session, so the landing never flashes.
func (s *Server) pageHome(w http.ResponseWriter, r *http.Request) {
	user, ok := s.currentUser(w, r)
	if !ok {
		return
	}
	if pagesQueryIs(r, "sso", "1") {
		if user != nil {
			pagesRedirect(w, "/")
			return
		}
		if s.cfg.OIDCConfigured() {
			pagesRedirect(w, "/api/auth/oidc")
			return
		}
	}
	if user != nil {
		s.renderPage(w, r, http.StatusOK, user, pageView{Page: "trips", Heading: "TabUp"})
		return
	}
	enroll := "/login?new=1"
	if s.cfg.OIDCConfigured() {
		enroll = s.cfg.EnrollURL
	}
	s.renderPage(w, r, http.StatusOK, nil, pageView{
		Page: "landing",
		Body: "landing",
		Landing: pageLanding{
			Enroll:           enroll,
			ProviderAccounts: pagesIsAbsoluteURL(enroll),
		},
	})
}

// GET /login — two ways in, decided by configuration. With a provider there
// is no password here: it sends people on, carrying `next`. Without one this
// is the local form. Signed in already, straight to where they were going.
func (s *Server) pageLogin(w http.ResponseWriter, r *http.Request) {
	user, ok := s.currentUser(w, r)
	if !ok {
		return
	}
	next := pagesSafeNext(r.URL.Query().Get("next"))
	if user != nil {
		pagesRedirect(w, next)
		return
	}
	if s.cfg.OIDCConfigured() {
		pagesRedirect(w, "/api/auth/oidc?next="+pagesEncodeURIComponent(next))
		return
	}
	s.renderPage(w, r, http.StatusOK, nil, pageView{Page: "login", Heading: "TabUp"})
}

// GET /settings — nothing to show without a session; `next` brings them back.
func (s *Server) pageSettings(w http.ResponseWriter, r *http.Request) {
	user, ok := s.currentUser(w, r)
	if !ok {
		return
	}
	if user == nil {
		pagesRedirect(w, "/login?next="+pagesEncodeURIComponent("/settings"))
		return
	}
	s.renderPage(w, r, http.StatusOK, user, pageView{Page: "settings", Title: "TabUp", HeadingKey: "settings.title"})
}

// GET /admin — a page you may not use is not a page you can open: a real
// 404 for anybody who is not the admin (and for everybody with a provider),
// like a trip you cannot see. Whether there is a panel is not worth telling.
func (s *Server) pageAdmin(w http.ResponseWriter, r *http.Request) {
	user, ok := s.currentUser(w, r)
	if !ok {
		return
	}
	if !s.auth.IsAdmin(user) {
		s.renderNotFound(w, r, user)
		return
	}
	s.renderPage(w, r, http.StatusOK, user, pageView{Page: "admin", Title: "TabUp", HeadingKey: "admin.title"})
}

// GET /recurring — the page asks for a session itself, as it did.
func (s *Server) pageRecurring(w http.ResponseWriter, r *http.Request) {
	user, ok := s.currentUser(w, r)
	if !ok {
		return
	}
	s.renderPage(w, r, http.StatusOK, user, pageView{Page: "recurring", HeadingKey: "recurring.tabRecurring"})
}

// GET /trip/{id} — the page reads the trip through the API, which decides who
// sees it; an id it cannot see shows the page's own "not found". Never indexed.
func (s *Server) pageTrip(w http.ResponseWriter, r *http.Request) {
	user, ok := s.currentUser(w, r)
	if !ok {
		return
	}
	s.renderPage(w, r, http.StatusOK, user, pageView{
		Page: "trip", Heading: "TabUp", Robots: pagesNoIndex, TripID: r.PathValue("id"),
	})
}

// GET /trip/{id}/print — the printable report. The gate is checked here, as
// Next did on the server: anybody who may not read the trip gets the 404
// page, not an empty report. The figures come from the API in the browser.
func (s *Server) pageTripPrint(w http.ResponseWriter, r *http.Request) {
	user, ok := s.currentUser(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !store.IsValidID(id) || user == nil {
		s.renderNotFound(w, r, user)
		return
	}
	level, err := store.AccessLevel(r.Context(), s.db, id, user.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !store.CanRead(level) {
		s.renderNotFound(w, r, user)
		return
	}
	s.renderPage(w, r, http.StatusOK, user, pageView{
		Page: "print", Title: "TabUp", Heading: "TabUp", Robots: pagesNoIndex, TripID: id,
	})
}

// GET /join/{token} — where an invitation lands, named on the server: the
// group, and the seat when the link was made for one person. What it offers
// depends on the instance (see templates/join.html). An expired or unknown
// token names nothing, exactly as the API answers it.
func (s *Server) pageJoin(w http.ResponseWriter, r *http.Request) {
	user, ok := s.currentUser(w, r)
	if !ok {
		return
	}
	token := r.PathValue("token")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "private, no-store")
	var invite *InviteDetails
	var err error
	if backend, ok := s.deps.Invites.(StoreInvites); ok && user != nil {
		invite, err = backend.readFor(r.Context(), token, user)
	} else {
		invite, err = s.deps.Invites.Read(r.Context(), token)
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.renderPage(w, r, http.StatusOK, user, s.joinView(r, user, token, invite))
}

// GET /reset/{token} — getting back into an account from a link the admin
// sent. With a provider the password is the provider's, so this screen does
// not exist: /login knows where to send people.
func (s *Server) pageReset(w http.ResponseWriter, r *http.Request) {
	if s.cfg.OIDCConfigured() {
		pagesRedirect(w, "/login")
		return
	}
	user, ok := s.currentUser(w, r)
	if !ok {
		return
	}
	s.renderPage(w, r, http.StatusOK, user, pageView{
		Page: "reset", HeadingKey: "reset.title", Robots: pagesNoIndex, Token: r.PathValue("token"),
	})
}

// GET /robots.txt — byte for byte what Next wrote from src/app/robots.ts. The
// disallowed paths are the ones that carry a credential or somebody's data.
func (s *Server) robotsTxt(w http.ResponseWriter, r *http.Request) {
	body := "User-Agent: *\nAllow: /\n" +
		"Disallow: /join/\nDisallow: /reset/\nDisallow: /trip/\nDisallow: /admin\n" +
		"Disallow: /api/\nDisallow: /recurring\nDisallow: /settings\n\n"
	if origin := s.publicOrigin(); origin != "" {
		body += "Host: " + origin + "\nSitemap: " + origin + "/sitemap.xml\n"
	}
	pagesMetadataRoute(w, "text/plain", body)
}

// GET /sitemap.xml — only the front page; without a public host there is no
// absolute URL to write, so it is empty rather than wrong.
func (s *Server) sitemapXML(w http.ResponseWriter, r *http.Request) {
	body := "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n" +
		"<urlset xmlns=\"http://www.sitemaps.org/schemas/sitemap/0.9\">\n"
	if origin := s.publicOrigin(); origin != "" {
		body += "<url>\n<loc>" + origin + "/</loc>\n" +
			"<changefreq>monthly</changefreq>\n<priority>1</priority>\n</url>\n"
	}
	body += "</urlset>\n"
	pagesMetadataRoute(w, "application/xml", body)
}

// GET /manifest.webmanifest — what src/app/manifest.ts served, byte for byte.
// `display: standalone` is the point of installing it.
func (s *Server) manifest(w http.ResponseWriter, r *http.Request) {
	pagesMetadataRoute(w, "application/manifest+json", pagesManifestJSON)
}

const pagesManifestJSON = `{"name":"TabUp — Shared Expense Tracker","short_name":"TabUp","description":"Track what everyone paid, in any currency, and see who owes whom. No account needed.","start_url":"/","scope":"/","display":"standalone","orientation":"portrait","background_color":"#141520","theme_color":"#141520","categories":["finance","travel","utilities"],"icons":[{"src":"/icon-192.png","sizes":"192x192","type":"image/png","purpose":"any"},{"src":"/icon-512.png","sizes":"512x512","type":"image/png","purpose":"any"},{"src":"/icon-maskable-512.png","sizes":"512x512","type":"image/png","purpose":"maskable"}]}`

// staticOrNotFound serves a file of the build or of public/, or the HTML
// not-found page (404). It is the catch-all of every path no route claims,
// so it never answers 200 for an unknown path.
func (s *Server) staticOrNotFound(w http.ResponseWriter, r *http.Request) {
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && web.HasStatic(r.URL.Path) {
		s.pages.static.ServeHTTP(w, r)
		return
	}
	user, err := s.auth.CurrentUser(r)
	if err != nil {
		// A not-found page is not worth a 500: drawn for nobody in particular.
		s.logger.Printf("[tabup] %s %s: %v", r.Method, r.URL.Path, err)
		user = nil
	}
	s.renderNotFound(w, r, user)
}
