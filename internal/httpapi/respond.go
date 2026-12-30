package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"regexp"
	"strings"

	"github.com/Ulzuhan/tabup/internal/apierr"
	"github.com/Ulzuhan/tabup/internal/jsstr"
	"github.com/Ulzuhan/tabup/internal/sessioncheck"
)

// writeJSON is NextResponse.json(v, {status}): `content-type:
// application/json`, no charset, no trailing newline, and <, > and & left as
// they are (JSON.stringify does not escape them; encoding/json does by
// default).
//
// A float64 -0 would print as "-0" where JSON.stringify prints "0": add 0
// (x + 0 turns -0 into +0) to any figure that can be a negative zero.
func writeJSON(w http.ResponseWriter, status int, v any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		log.Printf("[tabup] encode JSON: %v", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	body := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// Field is one extra key of a refusal, kept in the order given.
type Field struct {
	Key   string
	Value any
}

// fail is fail(code, status, extra) of src/lib/api-error.ts:
// {"error": <English sentence>, "code": <code>, ...extra}, keys in that order.
func fail(w http.ResponseWriter, code apierr.Code, status int, extra ...Field) {
	fields := append([]Field{{"error", apierr.Text(code)}, {"code", string(code)}}, extra...)
	writeJSON(w, status, orderedObject(fields))
}

// orderedObject marshals as a JSON object with its keys in slice order. A
// later key replaces an earlier one in place, as object spread does.
type orderedObject []Field

func (o orderedObject) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	seen := map[string]int{}
	var keys []string
	values := map[string]any{}
	for _, f := range o {
		if _, ok := seen[f.Key]; !ok {
			seen[f.Key] = len(keys)
			keys = append(keys, f.Key)
		}
		values[f.Key] = f.Value
	}
	for i, k := range keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		kb, _ := marshalNoEscape(k)
		buf.Write(kb)
		buf.WriteByte(':')
		vb, err := marshalNoEscape(values[k])
		if err != nil {
			return nil, err
		}
		buf.Write(vb)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

func marshalNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// internalError answers what Next answers for an exception nobody caught in a
// route handler: an empty 500. The cause goes to stderr only, as it did in
// Node (uncaught errors never reached error_log). Handlers that catch and
// record on purpose (logError + fail("save_failed", 500)) do that themselves.
func unavailableSession(w http.ResponseWriter, err error) bool {
	if !errors.Is(err, sessioncheck.ErrUnavailable) {
		return false
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Retry-After", "2")
	w.WriteHeader(http.StatusServiceUnavailable)
	return true
}

func (s *Server) internalError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, sessioncheck.ErrUnavailable) && (r.Method == http.MethodGet || r.Method == http.MethodHead) && !strings.HasPrefix(r.URL.Path, "/api/") {
		sessioncheck.RetryPage(w, r, "TabUp")
		return
	}
	if unavailableSession(w, err) {
		return
	}
	s.logger.Printf("[tabup] %s %s: %v", r.Method, r.URL.Path, err)
	w.WriteHeader(http.StatusInternalServerError)
}

// logError is logError(context, error) of src/lib/errors.ts: stderr plus the
// error_log table the admin reads. Use the context strings of the Node routes
// ("POST /api/trips/[id]/expense"), so the same failure keeps counting on one
// row whichever server hit it.
func (s *Server) logError(r *http.Request, context string, failure any) {
	s.errors.Record(r.Context(), context, failure)
}

// maxJSONBody bounds what jsonBody reads. Node read any size; no request this
// API accepts comes near 1 MiB, and reading without a bound is a way to make
// the server hold whatever a caller sends. Declared in docs/GO-PORT.md.
const maxJSONBody = 1 << 20

// jsonContentType is /^application\/json\s*(;|$)/i on the trimmed header.
var jsonContentType = regexp.MustCompile(`(?i)^application/json[\t\n\v\f\r \x{a0}\x{feff}\x{2028}\x{2029}\p{Zs}]*(;|$)`)

// Body is a JSON request body: always an object (jsonBody refuses the rest).
// Values are what encoding/json decodes into `any`: string, float64, bool,
// nil, map[string]any, []any. The accessors answer the `typeof` questions the
// TypeScript asked.
type Body map[string]any

// Has is `body.key !== undefined`: the key is present (null counts).
func (b Body) Has(key string) bool { _, ok := b[key]; return ok }

// Raw is the value as decoded (nil for absent or null).
func (b Body) Raw(key string) any { return b[key] }

// String is `typeof body.key === "string" ? body.key : ""`, with ok.
func (b Body) String(key string) (string, bool) {
	s, ok := b[key].(string)
	return s, ok
}

// Number is `typeof body.key === "number"`, with ok.
func (b Body) Number(key string) (float64, bool) {
	f, ok := b[key].(float64)
	return f, ok
}

// Bool is `typeof body.key === "boolean"`, with ok.
func (b Body) Bool(key string) (bool, bool) {
	v, ok := b[key].(bool)
	return v, ok
}

// IsNull is `body.key === null` (present and null).
func (b Body) IsNull(key string) bool {
	v, ok := b[key]
	return ok && v == nil
}

// jsonBody is jsonBody() of src/lib/body.ts: the body as an object, or
// ok=false for anything the route must answer with 400 bad_json:
//
//   - a Content-Type other than application/json (this is what closes CSRF
//     between sibling services: only text/plain, form and multipart bodies
//     can be sent cross-site without a preflight);
//   - a body that is not JSON (empty, truncated, a bare word);
//   - JSON that is not an object (null, a list, a number).
func jsonBody(r *http.Request) (Body, bool) {
	ct := jsstr.Trim(strings.Join(r.Header.Values("Content-Type"), ", "))
	if !jsonContentType.MatchString(ct) {
		return nil, false
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBody+1))
	if err != nil || len(raw) > maxJSONBody {
		return nil, false
	}
	// Response.json() decodes the text as UTF-8, which drops a leading BOM.
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	var parsed any
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&parsed); err != nil {
		return nil, false
	}
	// JSON.parse refuses anything after the value but whitespace.
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, false
	}
	obj, ok := parsed.(map[string]any)
	if !ok {
		return nil, false
	}
	return Body(obj), true
}
