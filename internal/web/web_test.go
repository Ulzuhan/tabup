package web

import (
	"regexp"
	"sort"
	"strings"
	"testing"
)

func TestStaticNameRefusesWhatIsNotTheSite(t *testing.T) {
	for path, want := range map[string]bool{
		"/assets/main-abc.js":   true,
		"/icon-192.png":         true,
		"/":                     false,
		"/.vite/manifest.json":  false,
		"/.gitkeep":             false,
		"/assets/../go.mod":     false,
		"//assets/main-abc.js":  false,
		"/assets/":              false,
		"/assets/.hidden/x.js":  false,
		"relative/icon-192.png": false,
	} {
		if _, ok := staticName(path); ok != want {
			t.Errorf("%q: %v, want %v", path, ok, want)
		}
	}
	if HasStatic("/.vite/manifest.json") || HasStatic("/assets") {
		t.Error("the manifest and directories are never files of the site")
	}
}

func TestCatalogAndFill(t *testing.T) {
	all, err := Messages()
	if err != nil {
		t.Fatal(err)
	}
	for _, locale := range []string{"es", "en", "fr", "de"} {
		c := all[locale]
		// Every key the Go templates read, in every language.
		for _, key := range []string{
			"language", "auth.signIn", "auth.name", "auth.email", "auth.password", "auth.passwordHint",
			"settings.title", "admin.title", "recurring.tabRecurring", "reset.title", "trip.goHome",
			"notFound.title", "notFound.hint", "notFound.home",
			"join.title", "join.subtitle", "join.subtitleSeat", "join.subtitleIn", "join.subtitleInSeat",
			"join.joinAs", "join.expired", "join.expiredHint", "join.createAccount", "join.signIn",
			"join.signInToJoin", "join.askAccount", "join.askAccountHint",
			"landing.headline", "landing.sub", "landing.getStarted", "landing.signIn", "landing.accountHint",
			"landing.features", "landing.ctaTitle", "landing.ctaBody", "landing.footer",
			"landing.demoTitle", "landing.demoTotal", "landing.demoSettle",
			"landing.f1Title", "landing.f1Body", "landing.f6Title", "landing.f6Body",
		} {
			if got := c.T(key); got == key || got == "" {
				t.Errorf("%s: %q missing", locale, key)
			}
		}
	}
	if got := all["en"].T("nope.missing"); got != "nope.missing" {
		t.Errorf("a missing key comes back as itself: %q", got)
	}
	got := Fill("Join {trip}. Your place, “{name}”, {other} {a b}", map[string]string{"trip": "Rome", "name": "<carla>"})
	if got != "Join Rome. Your place, “<carla>”, {other} {a b}" {
		t.Errorf("fill: %q", got)
	}
}

func TestTemplatesParse(t *testing.T) {
	tmpl, err := Templates()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"document", "header", "footer", "landing", "join", "notfound", "placeholder"} {
		if tmpl.Lookup(name) == nil {
			t.Errorf("template %q is not defined", name)
		}
	}
	if !strings.Contains(tmpl.DefinedTemplates(), "icon-compass") {
		t.Error("icons not parsed")
	}
}

// Missing placeholders silently lose amounts, names and counts in the client.
func TestAllLocalePlaceholders(t *testing.T) {
	all, err := Messages()
	if err != nil {
		t.Fatal(err)
	}
	vars := regexp.MustCompile(`\{\w+\}`)
	signature := func(s string) string {
		matches := vars.FindAllString(s, -1)
		sort.Strings(matches)
		return strings.Join(matches, ",")
	}
	for section, data := range all["es"] {
		fields, ok := data.(map[string]any)
		if !ok {
			continue
		}
		for field := range fields {
			key := section + "." + field
			want := signature(all["es"].T(key))
			for _, locale := range []string{"en", "fr", "de"} {
				value := all[locale].T(key)
				if strings.TrimSpace(value) == "" || value == key || signature(value) != want {
					t.Errorf("%s: check translation and variables for %s", locale, key)
				}
			}
		}
	}
}
