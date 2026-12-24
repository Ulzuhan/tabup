package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/Ulzuhan/tabup/internal/auth"
	"github.com/Ulzuhan/tabup/internal/jsstr"
	"github.com/Ulzuhan/tabup/internal/web"
)

// The document every page shares (internal/web/templates/document.html) and
// what goes into it. Owned by the web domain, like stub_pages.go.

const (
	// The robots meta the trip, invitation and reset layouts set: the path is
	// a credential or somebody's data. robots.txt disallows them as well.
	pagesNoIndex = "noindex, nofollow"
	// What Next sent with every page: it depends on who asks.
	pagesHTMLCache = "private, no-cache, no-store, max-age=0, must-revalidate"
)

// pageSources is the module each page imports first (src/app/routes.tsx),
// so its chunk can be preloaded with the entry.
var pageSources = map[string]string{
	"landing":   "src/components/landing.tsx",
	"trips":     "src/app/trips-view.tsx",
	"login":     "src/app/login/local-form.tsx",
	"settings":  "src/app/settings/settings-form.tsx",
	"admin":     "src/app/admin/admin-panel.tsx",
	"recurring": "src/app/recurring/recurring-page.tsx",
	"trip":      "src/app/trip/trip-page.tsx",
	"print":     "src/app/trip/print-page.tsx",
	"join":      "src/app/join/join-page.tsx",
	"reset":     "src/app/reset/reset-page.tsx",
	"notfound":  "src/app/not-found.tsx",
}

// pageView is what a handler decides about its page; renderPage adds what
// every page carries (language, theme, session, assets, metadata).
type pageView struct {
	// Page is data-page: which component src/app/routes.tsx mounts.
	Page string
	// Body is what Go writes inside the frame: "landing", "join", "notfound",
	// or "" for the landmarks only.
	Body string
	// Title of the document; the site title when empty.
	Title string
	// Heading of the landmarks-only body, literal or as a message key.
	Heading    string
	HeadingKey string
	Robots     string
	TripID     string
	Token      string
	InviteJSON string
	Landing    pageLanding
	Join       pageJoin

	// Filled by renderPage.
	Lang        string
	Theme       string
	SiteTitle   string
	Description string
	ImageAlt    string
	Origin      string
	Nonce       string
	Assets      web.Assets
	Preload     []string
	M           web.Catalog
	SessionJSON string
	AccountURL  string
	SessionURL  string
	EnrollURL   string
	Provider    bool
	FooterLinks bool
	User        *pageUser
	Switcher    []pageService
}

// pageLanding is what the landing's buttons point at.
type pageLanding struct {
	// Enroll is where "Create account" goes: the local form, the provider's
	// enrolment flow, or nowhere ("") — then "Sign in" is the only button.
	Enroll string
	// ProviderAccounts adds the hint that the same button asks for access.
	ProviderAccounts bool
}

// pageJoin is the invitation as the page tells it.
type pageJoin struct {
	Live      bool
	SignedIn  bool
	Provider  bool
	Subtitle  string
	JoinAs    string
	SignInURL string
	EnrollURL string
}

// pageUser is the account menu's button in the header.
type pageUser struct {
	Shown  string
	Avatar string
}

// pageService is one KaiCorp tool in the app switcher and the footer.
type pageService struct {
	Name, URL, Desc, Href string
	Current               bool
}

var pagesServices = []pageService{
	{Name: "TabUp", URL: "https://tabup.kaicorplabs.com", Desc: "Shared expenses", Current: true},
	{Name: "QR-Forge", URL: "https://qr.kaicorplabs.com", Desc: "Dynamic QR codes"},
	{Name: "DocDrop", URL: "https://docdrop.kaicorplabs.com", Desc: "Encrypted file drops"},
	{Name: "SecretDrop", URL: "https://secret.kaicorplabs.com", Desc: "One-time secrets"},
	{Name: "Pixelforge", URL: "https://pixel.kaicorplabs.com", Desc: "Image tools"},
	{Name: "LinkUp", URL: "https://link.kaicorplabs.com", Desc: "Privacy short links"},
	{Name: "TripPanel", URL: "https://trippanel.kaicorplabs.com", Desc: "Group travel itineraries"},
}

// pageSession is the session as the browser receives it: publicUser plus
// `admin`, and how many accounts wait for approval — what the Next layout
// resolved for the header.
type pageSession struct {
	User             *pageSessionUser `json:"user"`
	PendingApprovals int              `json:"pendingApprovals"`
}

type pageSessionUser struct {
	auth.PublicUser
	Admin bool `json:"admin"`
}

// renderPage writes the document of a page with the given status.
func (s *Server) renderPage(w http.ResponseWriter, r *http.Request, status int, user *auth.User, v pageView) {
	if user != nil {
		w.Header().Set("X-TabUp-Account", user.ID)
	}
	lang := pagesLocale(r)
	v.Lang = lang
	v.Theme = pagesTheme(r)
	v.M = s.pages.messages[lang]
	v.SiteTitle = "TabUp — " + v.M.T("demo.title")
	if v.Title == "" {
		v.Title = v.SiteTitle
	}
	v.Description = v.M.T("landing.sub")
	v.ImageAlt = "TabUp — " + v.M.T("landing.demoSettle")
	v.Origin = s.publicOrigin()
	v.Nonce = Nonce(r)
	v.Assets = s.pages.assets
	if v.Assets.Script != "" {
		v.Preload = v.Assets.Preload(pageSources[v.Page])
	}
	if v.Heading == "" && v.HeadingKey != "" {
		v.Heading = v.M.T(v.HeadingKey)
	}
	v.AccountURL = s.cfg.AccountURL
	v.Provider = s.cfg.OIDCConfigured()
	if v.Provider {
		v.SessionURL = s.cfg.AccountSessionURL
		v.EnrollURL = s.cfg.EnrollURL
	}
	v.FooterLinks = s.cfg.FooterLinks
	v.Switcher = make([]pageService, len(pagesServices))
	for i, svc := range pagesServices {
		svc.Href = svc.URL
		if user != nil && !svc.Current {
			svc.Href = svc.URL + "/?sso=1"
		}
		v.Switcher[i] = svc
	}

	session := pageSession{}
	if user != nil {
		admin := s.auth.IsAdmin(user)
		session.User = &pageSessionUser{PublicUser: user.Public(), Admin: admin}
		if admin {
			pending, err := s.auth.PendingUsers(r.Context())
			if err != nil {
				s.internalError(w, r, err)
				return
			}
			session.PendingApprovals = len(pending)
		}
		v.User = pagesAccountButton(user)
	}
	sessionJSON, err := json.Marshal(session)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	v.SessionJSON = string(sessionJSON)

	// Rendered before anything is written, so a template error is a clean 500
	// and not half a page.
	var buf bytes.Buffer
	if err := s.pages.templates.ExecuteTemplate(&buf, "document", v); err != nil {
		s.internalError(w, r, fmt.Errorf("page %s: %w", v.Page, err))
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", pagesHTMLCache)
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

// renderNotFound is the not-found page, with a real 404. Next added a
// noindex of its own to it.
func (s *Server) renderNotFound(w http.ResponseWriter, r *http.Request, user *auth.User) {
	s.renderPage(w, r, http.StatusNotFound, user, pageView{Page: "notfound", Body: "notfound", Robots: "noindex"})
}

// joinView is the invitation page for this visitor.
func (s *Server) joinView(r *http.Request, user *auth.User, token string, invite *InviteDetails) pageView {
	v := pageView{Page: "join", Body: "join", Robots: pagesNoIndex, Token: token}
	if invite == nil {
		return v
	}
	m := s.pages.messages[pagesLocale(r)]
	memberName := ""
	if invite.MemberName != nil {
		memberName = *invite.MemberName
	}
	vars := map[string]string{"trip": invite.TripName, "name": memberName}
	key := "join.subtitle"
	switch {
	case user != nil && memberName != "":
		key = "join.subtitleInSeat"
	case user != nil:
		key = "join.subtitleIn"
	case memberName != "":
		key = "join.subtitleSeat"
	}
	v.Join = pageJoin{
		Live:     true,
		SignedIn: user != nil,
		Provider: s.cfg.OIDCConfigured(),
		Subtitle: web.Fill(m.T(key), vars),
	}
	if user != nil {
		v.Join.JoinAs = web.Fill(m.T("join.joinAs"), map[string]string{"name": user.Name})
	}
	if v.Join.Provider {
		v.Join.SignInURL = "/api/auth/oidc?next=" + pagesEncodeURIComponent("/join/"+token)
		v.Join.EnrollURL = s.cfg.EnrollURL
	}
	invited, err := json.Marshal(struct {
		TripName      string   `json:"tripName"`
		MemberName    *string  `json:"memberName"`
		ExpiresAt     int64    `json:"expiresAt,omitempty"`
		Balance       *float64 `json:"balance,omitempty"`
		Currency      string   `json:"currency,omitempty"`
		AlreadySeated bool     `json:"alreadySeated,omitempty"`
	}{invite.TripName, invite.MemberName, invite.ExpiresAt, invite.Balance, invite.Currency, invite.AlreadySeated})
	if err == nil {
		v.InviteJSON = string(invited)
	}
	return v
}

// pagesAccountButton is what KaiCorpAccountMenu shows before it is opened:
// the face, or the first letter of the name (of the address when there is
// no name).
func pagesAccountButton(u *auth.User) *pageUser {
	shown := jsstr.Trim(u.Name)
	if shown == "" {
		shown, _, _ = strings.Cut(u.Email, "@")
	}
	avatar := strings.ToUpper(jsstr.Slice(shown, 1))
	if u.Emoji != nil && *u.Emoji != "" {
		avatar = *u.Emoji
	}
	return &pageUser{Shown: shown, Avatar: avatar}
}

// publicOrigin is https://TABUP_PUBLIC_HOST, for canonical, OpenGraph,
// robots and the sitemap; "" when unset — a canonical pointing at localhost
// is worse than none.
func (s *Server) publicOrigin() string {
	if s.cfg.PublicHost == "" {
		return ""
	}
	return "https://" + s.cfg.PublicHost
}

// Only the home page accepts a language link. Private routes use the cookie.
func pagesLocale(r *http.Request) string {
	if r.URL.Path == "/" {
		switch lang := r.URL.Query().Get("lang"); lang {
		case "en", "es", "fr", "de":
			return lang
		}
	}
	switch lang := auth.CookieValue(r, "tabup_locale"); lang {
	case "es", "fr", "de":
		return lang
	}
	return "en"
}

// pagesTheme is an explicit theme from its cookie; "" means whatever the
// device prefers, which the CSS resolves on its own.
func pagesTheme(r *http.Request) string {
	if v := auth.CookieValue(r, "tabup_theme"); v == "light" || v == "dark" {
		return v
	}
	return ""
}

// pagesRedirect is Next's redirect() from a page: 307, and private.
func pagesRedirect(w http.ResponseWriter, location string) {
	h := w.Header()
	h.Set("Location", location)
	h.Set("Cache-Control", pagesHTMLCache)
	w.WriteHeader(http.StatusTemporaryRedirect)
}

// pagesMetadataRoute answers robots.txt, sitemap.xml and the manifest with
// the headers Next gave its metadata routes.
func pagesMetadataRoute(w http.ResponseWriter, contentType, body string) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Cache-Control", "public, max-age=0, must-revalidate")
	_, _ = w.Write([]byte(body))
}

// pagesQueryIs is `searchParams.key === value`: one value, exactly that one
// (a repeated parameter arrives in Next as a list, which is never equal).
func pagesQueryIs(r *http.Request, key, value string) bool {
	values := r.URL.Query()[key]
	return len(values) == 1 && values[0] == value
}

// pagesSafeNext is safeNext() of src/lib/oidc.ts: a path on this site, never
// another origin (`//evil.example`, `/\evil.example`), control characters
// dropped; anything else is "/".
func pagesSafeNext(raw string) string {
	if raw == "" {
		return "/"
	}
	clean := strings.Map(func(r rune) rune {
		if r <= 0x1f || r == 0x7f {
			return -1
		}
		return r
	}, raw)
	if !strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "//") || strings.HasPrefix(clean, "/\\") {
		return "/"
	}
	return clean
}

// pagesEncodeURIComponent is JavaScript's encodeURIComponent: everything but
// A–Z a–z 0–9 - _ . ! ~ * ' ( ) percent-encoded as UTF-8, in upper case.
func pagesEncodeURIComponent(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			strings.IndexByte("-_.!~*'()", c) >= 0 {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&15])
	}
	return b.String()
}

// pagesIsAbsoluteURL is /^https?:\/\//: an enrolment link at a provider, as
// opposed to the local form.
func pagesIsAbsoluteURL(raw string) bool {
	return strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://")
}
