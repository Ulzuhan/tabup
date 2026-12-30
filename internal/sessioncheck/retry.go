package sessioncheck

import (
	"html/template"
	"net/http"
	"strconv"
	"strings"
)

// A verification outage is recoverable. Keep the cookie and retry only a
// document navigation. No script, external resource or automatic POST replay.
type retryCopy struct{ Title, Body, Action string }

var translations = map[string]retryCopy{
	"en": {"We couldn’t check your session", "Your session may still be active. Wait a moment, then try again.", "Try again"},
	"es": {"No hemos podido comprobar tu sesión", "Tu sesión puede seguir activa. Espera un momento y vuelve a intentarlo.", "Volver a intentar"},
	"fr": {"Impossible de vérifier votre session", "Votre session est peut-être toujours active. Patientez un instant, puis réessayez.", "Réessayer"},
	"de": {"Sitzung konnte nicht geprüft werden", "Deine Sitzung ist möglicherweise noch aktiv. Warte einen Moment und versuche es dann erneut.", "Erneut versuchen"},
}

func retryPreferences(r *http.Request, app string) (string, string) {
	query := r.URL.Query()
	pref := func(field, local string) string {
		name := field
		if field == "theme" {
			name = "kc_theme"
		}
		if q := query[name]; len(q) == 1 {
			_, lang := translations[q[0]]
			if field == "lang" && lang || field == "theme" && (q[0] == "light" || q[0] == "dark" || q[0] == "system") {
				return q[0]
			}
		}
		for _, key := range []string{"kc_ui_" + field, local} {
			if key == local && app != "TabUp" {
				continue
			}
			if c := r.CookiesNamed(key); len(c) == 1 {
				return c[0].Value
			}
		}
		return ""
	}
	lang, theme := pref("lang", "tabup_locale"), pref("theme", "tabup_theme")
	if theme != "light" && theme != "dark" {
		theme = "system"
	}
	if _, ok := translations[lang]; !ok {
		lang = "en"
		best := 0.0
		for _, value := range strings.Split(r.Header.Get("Accept-Language"), ",") {
			tag, q, weighted := strings.Cut(value, ";")
			code, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(tag)), "-")
			if _, ok := translations[code]; !ok {
				continue
			}
			weight := 1.0
			if weighted {
				number, ok := strings.CutPrefix(strings.TrimSpace(q), "q=")
				w, err := strconv.ParseFloat(number, 64)
				if !ok || err != nil {
					continue
				}
				weight = w
			}
			if weight > best && weight <= 1 {
				best, lang = weight, code
			}
		}
	}
	return lang, theme
}

// RetryPage is for normal page loads only. API clients retain the original response format.
func RetryPage(w http.ResponseWriter, r *http.Request, app string) {
	lang, theme := retryPreferences(r, app)
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Language", lang)
	h.Set("Cache-Control", "private, no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Retry-After", "2")
	w.WriteHeader(http.StatusServiceUnavailable)
	if r.Method == http.MethodHead {
		return
	}
	_ = retryTemplate.Execute(w, struct {
		Lang, Theme, App string
		retryCopy
	}{lang, theme, app, translations[lang]})
}

var retryTemplate = template.Must(template.New("retry").Parse(`<!doctype html>
<html lang="{{.Lang}}" data-theme="{{.Theme}}"><head>
<meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex,nofollow"><title>{{.Title}} · {{.App}}</title>
<style>
*{box-sizing:border-box}
:root{color-scheme:dark;--bg:#0a101a;--card:#111c2b;--ink:#f4f8ff;--dim:#b7c8db;--line:#29394f;--accent:#9bd4ff;--button:#e8f3ff;--label:#101d2c}
:root[data-theme=light]{color-scheme:light;--bg:#f3f7fc;--card:#fff;--ink:#112036;--dim:#405772;--line:#d5dfed;--accent:#145e9a;--button:#155891;--label:white}
@media(prefers-color-scheme:light){:root[data-theme=system]{color-scheme:light;--bg:#f3f7fc;--card:#fff;--ink:#112036;--dim:#405772;--line:#d5dfed;--accent:#145e9a;--button:#155891;--label:white}}
body{margin:0;display:grid;min-height:100vh;min-height:100svh;place-items:center;background:var(--bg);color:var(--ink);padding:20px;font:16px/1.55 system-ui,sans-serif}
main{width:min(100%,470px);min-width:0;border:1px solid var(--line);border-radius:20px;background:var(--card);padding:clamp(21px,6vw,38px);overflow-wrap:anywhere}
header,a{display:flex;align-items:center;gap:10px;font-weight:680}
header{color:var(--accent);font-size:17px}
small{font:13px ui-monospace,monospace;margin-left:auto;color:var(--dim)}
h1{font-size:clamp(24px,6vw,31px);line-height:1.14;letter-spacing:-.035em;margin:26px 0 13px;text-wrap:balance}
p{margin:0;color:var(--dim)}
a{margin-top:26px;padding:12px 18px;border-radius:10px;background:var(--button);color:var(--label);text-decoration:none;justify-content:center;text-align:center}
a:hover{text-decoration:underline}a:focus-visible{outline:3px solid var(--accent);outline-offset:4px}svg{flex-shrink:0}
</style></head><body><main>
<header><svg width="23" height="23" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="9"/><path d="M12 6v6l4 2"/></svg>{{.App}} <small>503</small></header>
<h1>{{.Title}}</h1><p>{{.Body}}</p>
<a href="" data-session-retry><svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 11a9 9 0 1 1 2 7M3 5v6h6"/></svg>{{.Action}}</a>
</main></body></html>`))
