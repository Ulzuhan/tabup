// Package web carries inside the binary what the browser needs: the Vite build
// (scripts, styles, fonts) together with public/ (icons, og.jpg, sw.js), the
// templates of the HTML Go writes itself, and the interface strings those
// templates use. One file to deploy; no static volume and no Node.
package web

import (
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var dist embed.FS

//go:embed templates/*.html
var templateFiles embed.FS

// messages.json is src/i18n/messages.ts, written by the Vite build
// (vite.config.mts) and committed, so this package builds without Node.
//
//go:embed messages.json
var messagesJSON []byte

// ─── The build ─────────────────────────────────────────────────────────────

// Assets are the hashed names of this build, read from Vite's manifest rather
// than written by hand: a stale name is a blank page that says nothing.
type Assets struct {
	// Script is the entry module ("" when the binary was built without a Vite
	// build: the API still works, the pages have no interface).
	Script string
	Styles []string
	// Fonts are preloaded, so the text is not drawn twice.
	Fonts []string

	// chunks is every module of the build by its source path, for preloading
	// the one a page will import first.
	chunks map[string]manifestEntry
}

type manifestEntry struct {
	File    string   `json:"file"`
	CSS     []string `json:"css"`
	Assets  []string `json:"assets"`
	Imports []string `json:"imports"`
	IsEntry bool     `json:"isEntry"`
}

// LoadAssets reads the manifest of the embedded build. No build is not an
// error: the binary serves the API and plain pages, which is what the HTTP
// suites need from a binary built without Node.
func LoadAssets() (Assets, error) {
	raw, err := dist.ReadFile("dist/.vite/manifest.json")
	if err != nil {
		return Assets{}, nil
	}
	var manifest map[string]manifestEntry
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return Assets{}, fmt.Errorf("vite manifest: %w", err)
	}
	a := Assets{chunks: manifest}
	for _, e := range manifest {
		if !e.IsEntry {
			continue
		}
		a.Script = "/" + e.File
		for _, css := range e.CSS {
			a.Styles = append(a.Styles, "/"+css)
		}
		for _, asset := range e.Assets {
			if strings.HasSuffix(asset, ".woff2") {
				a.Fonts = append(a.Fonts, "/"+asset)
			}
		}
	}
	if a.Script == "" {
		return Assets{}, fmt.Errorf("vite manifest has no entry")
	}
	return a, nil
}

// Preload lists, for <link rel="modulepreload">, the chunks the entry imports
// and the module of a page's source file with the chunks it imports: they then
// download alongside the entry instead of one after another. Vite writes
// these links itself when it owns the HTML; here Go does. An unknown source
// only loses the page's share of that.
func (a Assets) Preload(source string) []string {
	var out []string
	seen := map[string]bool{}
	var walk func(key string)
	walk = func(key string) {
		e, ok := a.chunks[key]
		if !ok || seen[key] {
			return
		}
		seen[key] = true
		if !e.IsEntry {
			out = append(out, "/"+e.File)
		}
		for _, imp := range e.Imports {
			walk(imp)
		}
	}
	for key, e := range a.chunks {
		if e.IsEntry {
			walk(key)
		}
	}
	walk(source)
	return out
}

// ─── Static files ──────────────────────────────────────────────────────────

// HasStatic says whether path is a file of the build or of public/ that
// Static serves. Never the manifest, never a directory.
func HasStatic(urlPath string) bool {
	name, ok := staticName(urlPath)
	if !ok {
		return false
	}
	info, err := fs.Stat(dist, name)
	return err == nil && !info.IsDir()
}

// staticName maps a request path onto the embedded tree. Any segment that
// starts with a dot is refused: that covers .vite/ (the manifest belongs to
// the build, not to the site) and .gitkeep.
func staticName(urlPath string) (string, bool) {
	clean := path.Clean("/" + urlPath)
	if clean == "/" || clean != urlPath {
		return "", false
	}
	for _, seg := range strings.Split(clean[1:], "/") {
		if seg == "" || strings.HasPrefix(seg, ".") {
			return "", false
		}
	}
	return "dist" + clean, true
}

// Static serves the build and public/. Files under /assets/ carry a content
// hash and are cached for a year. Always revalidate the service worker,
// whose URL and scope must stay stable across deployments. Other fixed
// assets can be cached for one hour. Callers check HasStatic first.
func Static() http.Handler {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // "dist" is embedded; Sub cannot fail on it
	}
	files := http.FileServerFS(sub)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !HasStatic(r.URL.Path) {
			http.NotFound(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else if r.URL.Path == "/sw.js" {
			w.Header().Set("Cache-Control", "no-store, max-age=0, must-revalidate")
			w.Header().Set("CDN-Cache-Control", "no-store")
			w.Header().Set("Cloudflare-CDN-Cache-Control", "no-store")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=3600")
		}
		files.ServeHTTP(w, r)
	})
}

// ─── Strings ───────────────────────────────────────────────────────────────

// Catalog is one language of src/i18n/messages.ts: sections of strings, and a
// few top-level strings.
type Catalog map[string]any

// Messages returns the catalog of every language, by locale.
func Messages() (map[string]Catalog, error) {
	var all map[string]Catalog
	if err := json.Unmarshal(messagesJSON, &all); err != nil {
		return nil, fmt.Errorf("messages.json: %w", err)
	}
	return all, nil
}

// T is the client's t() without variables: "section.key" or "key". A missing
// string comes back as its key, as the React side does, so a renamed key is
// visible instead of an empty heading.
func (c Catalog) T(key string) string {
	section, rest, nested := strings.Cut(key, ".")
	v, ok := c[section]
	if !ok {
		return key
	}
	if !nested {
		if s, ok := v.(string); ok {
			return s
		}
		return key
	}
	if m, ok := v.(map[string]any); ok {
		if s, ok := m[rest].(string); ok {
			return s
		}
	}
	return key
}

// Fill replaces {name} placeholders, as the client's t(key, vars) does. An
// unknown placeholder is left as it is.
func Fill(text string, vars map[string]string) string {
	var b strings.Builder
	for {
		open := strings.IndexByte(text, '{')
		if open < 0 {
			break
		}
		end := strings.IndexByte(text[open:], '}')
		if end < 0 {
			break
		}
		name := text[open+1 : open+end]
		if !isWord(name) {
			// Not a placeholder; a later "{" may still start one.
			b.WriteString(text[:open+1])
			text = text[open+1:]
			continue
		}
		b.WriteString(text[:open])
		if v, ok := vars[name]; ok {
			b.WriteString(v)
		} else {
			b.WriteString(text[open : open+end+1])
		}
		text = text[open+end+1:]
	}
	b.WriteString(text)
	return b.String()
}

// isWord is \w+.
func isWord(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return true
}

// ─── Templates ─────────────────────────────────────────────────────────────

// Templates parses the page templates. The data each one expects is built in
// internal/httpapi (pages_render.go); every template reads the catalog as .M.
func Templates() (*template.Template, error) {
	funcs := template.FuncMap{
		"t": func(c Catalog, key string) string { return c.T(key) },
		// The landing's worked example: the sample uses decimal commas outside English.
		"euro": func(lang string, n float64) string {
			s := fmt.Sprintf("%.2f", n)
			if lang != "en" {
				return strings.Replace(s, ".", ",", 1) + "\u00a0€"
			}
			return "€" + s
		},
	}
	return template.New("pages").Funcs(funcs).ParseFS(templateFiles, "templates/*.html")
}
