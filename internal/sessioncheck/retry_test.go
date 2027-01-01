package sessioncheck

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRetryPage(t *testing.T) {
	for _, tc := range []struct{ target, cookies, header, lang, theme string }{
		{"/", "", "", "en", "system"},
		{"/?lang=es&kc_theme=light", "kc_ui_lang=fr; kc_ui_theme=dark", "en-US", "es", "light"},
		{"/", "kc_ui_lang=de; kc_ui_theme=dark", "es-ES", "de", "dark"},
		{"/", "", "pt, de-DE;q=0.3, fr-FR;q=0.8, es;q=0.2", "fr", "system"},
		{"/", "tabup_locale=fr; tabup_theme=light", "en-US", "fr", "light"},
		{"/?lang=bad&kc_theme=bad", "kc_ui_lang=bad; kc_ui_theme=bad", "en-GB", "en", "system"},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.target, nil)
		req.Header.Set("Cookie", "session=private-marker; "+tc.cookies)
		req.Header.Set("Accept-Language", tc.header)
		rr := httptest.NewRecorder()
		RetryPage(rr, req, "TabUp")
		body := rr.Body.String()
		if rr.Code != 503 || rr.Header().Get("Content-Language") != tc.lang || rr.Header().Get("Retry-After") != "2" ||
			rr.Header().Get("Cache-Control") != "private, no-store" || rr.Header().Get("Set-Cookie") != "" ||
			!strings.Contains(body, `<html lang="`+tc.lang+`" data-theme="`+tc.theme+`"`) ||
			strings.Contains(body, "private-marker") || strings.Contains(body, "<script") ||
			!strings.Contains(body, `<a href="" data-session-retry`) || !strings.Contains(body, translations[tc.lang].Action) {
			t.Fatalf("retry page for %s (%s)", tc.lang, tc.theme)
		}
	}
	rr := httptest.NewRecorder()
	RetryPage(rr, httptest.NewRequest(http.MethodHead, "/", nil), "test")
	if rr.Code != 503 || rr.Body.Len() != 0 {
		t.Fatal("HEAD must be empty")
	}
}
