package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ulzuhan/tabup/internal/auth"
	"github.com/Ulzuhan/tabup/internal/config"
	"github.com/Ulzuhan/tabup/internal/db"
	"github.com/Ulzuhan/tabup/internal/rates"
)

// ─── Harness ────────────────────────────────────────────────────────

type integEnv struct {
	ts      *httptest.Server
	srv     *Server
	db      *sql.DB
	dataDir string
	ollama  *integOllama
}

type integOllama struct {
	calls int
	reply string
}

// integFixedRates converts at 1 EUR = usd USD, and fails for anything else.
type integFixedRates struct{ usd float64 }

func (f *integFixedRates) Convert(_ context.Context, amount float64, from, to string, _ int64) (Conversion, error) {
	if from == to {
		return Conversion{Amount: RoundCents(amount), RateUsed: true}, nil
	}
	if from == "USD" && to == "EUR" {
		return Conversion{Amount: RoundCents(amount / f.usd), RateUsed: true}, nil
	}
	return Conversion{}, ErrNoRate
}

func newIntegEnv(t *testing.T, deps Deps) *integEnv {
	t.Helper()
	dir := t.TempDir()
	sqlDB, err := db.Open(filepath.Join(dir, "tabup.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	if err := db.Migrate(context.Background(), sqlDB, nil); err != nil {
		t.Fatal(err)
	}
	env := &integEnv{db: sqlDB, dataDir: dir, ollama: &integOllama{
		reply: `{"response":"{\"merchant\":\"Bar Pepe\",\"total\":12.5,\"currency\":\"EUR\",\"category\":\"food\"}"}`}}
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		env.ollama.calls++
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = w.Write([]byte(env.ollama.reply))
	}))
	t.Cleanup(fake.Close)
	cfg := config.Config{
		Registration: config.RegistrationOpen,
		DataDir:      dir,
		ReceiptsDir:  filepath.Join(dir, "receipts"),
		OllamaURL:    fake.URL,
		OCRModel:     "modelo-de-pruebas",
		OCRTimeout:   5 * time.Second,
		PushSubject:  "mailto:tabup@localhost",
	}
	s, err := New(Options{
		Config: cfg, DB: sqlDB, Deps: deps,
		Auth:   auth.New(sqlDB, auth.Options{Registration: config.RegistrationOpen}),
		Logger: log.New(io.Discard, "", 0),
	})
	if err != nil {
		t.Fatal(err)
	}
	env.srv = s
	env.ts = httptest.NewServer(s)
	t.Cleanup(env.ts.Close)
	return env
}

type integReply struct {
	status int
	body   string
	header http.Header
}

func (r integReply) json(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(r.body), &m); err != nil {
		t.Fatalf("not JSON (%d): %q", r.status, r.body)
	}
	return m
}

type integClient struct {
	env    *integEnv
	cookie string
	userID string
}

func (c *integClient) call(t *testing.T, method, path string, body io.Reader, headers map[string]string) integReply {
	t.Helper()
	req, _ := http.NewRequest(method, c.env.ts.URL+path, body)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if c.cookie != "" {
		req.Header.Set("Cookie", c.cookie)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if sc := res.Header.Get("Set-Cookie"); sc != "" {
		c.cookie = strings.SplitN(sc, ";", 2)[0]
	}
	b, _ := io.ReadAll(res.Body)
	return integReply{res.StatusCode, string(b), res.Header}
}

func (c *integClient) jsonCall(t *testing.T, method, path, body string) integReply {
	t.Helper()
	var r io.Reader
	if body != "" || method != "GET" {
		r = strings.NewReader(body)
	}
	return c.call(t, method, path, r, nil)
}

func (env *integEnv) register(t *testing.T, name string) *integClient {
	t.Helper()
	c := &integClient{env: env}
	email := strings.ToLower(name) + "@example.com"
	res := c.jsonCall(t, "POST", "/api/auth/register",
		`{"email":"`+email+`","name":"`+name+`","password":"a long enough password"}`)
	if res.status != 200 {
		t.Fatalf("register %s: %d %s", name, res.status, res.body)
	}
	if err := env.db.QueryRow(`SELECT id FROM users WHERE email = ?`, email).Scan(&c.userID); err != nil {
		t.Fatal(err)
	}
	return c
}

func (env *integEnv) trip(t *testing.T, owner *integClient) string {
	t.Helper()
	id := db.NewID()
	if _, err := env.db.Exec(`INSERT INTO trips (id, name, created_at, updated_at, owner_id) VALUES (?, 'Fotos', 0, 0, ?)`,
		id, owner.userID); err != nil {
		t.Fatal(err)
	}
	return id
}

// ─── Recurring ──────────────────────────────────────────────────────

func TestRecurringRoutes(t *testing.T) {
	usd := &integFixedRates{usd: 1.25}
	env := newIntegEnv(t, Deps{Rates: usd})
	ana := env.register(t, "Ana")
	anon := &integClient{env: env}

	for _, path := range []string{"/api/recurring", "/api/recurring/export"} {
		if r := anon.jsonCall(t, "GET", path, ""); r.status != 401 || r.body != `{"error":"`+r.json(t)["error"].(string)+`","code":"signin_required"}` {
			t.Errorf("%s signed out: %d %s", path, r.status, r.body)
		}
	}
	if r := anon.jsonCall(t, "POST", "/api/recurring", "{}"); r.status != 401 {
		t.Errorf("POST signed out: %d", r.status)
	}

	r := ana.jsonCall(t, "POST", "/api/recurring", `{"name":"alquiler","amount":"12,50","currency":"EUR","period":"monthly"}`)
	if r.status != 200 {
		t.Fatalf("create: %d %s", r.status, r.body)
	}
	item := r.json(t)
	if item["amount"] != 12.5 || item["amountBase"] != 12.5 || item["chargeMonth"] != nil || item["note"] != nil {
		t.Errorf("created %s", r.body)
	}
	for _, key := range []string{"chargeMonth", "endedAt", "note"} {
		if !strings.Contains(r.body, `"`+key+`":null`) {
			t.Errorf("%s must be null, not omitted: %s", key, r.body)
		}
	}
	if r := ana.jsonCall(t, "POST", "/api/recurring", `{"name":"basura","amount":"9zzz"}`); r.status != 400 || r.json(t)["code"] != "amount_range" {
		t.Errorf("9zzz: %d %s", r.status, r.body)
	}
	if r := ana.jsonCall(t, "POST", "/api/recurring", `{"name":"x","amount":5,"currency":"MXN"}`); r.status != 400 || r.json(t)["code"] != "rate_unavailable" {
		t.Errorf("no rate: %d %s", r.status, r.body)
	}
	for _, body := range []string{"{no-es-json", "", "hola", "null", "[1,2]"} {
		if r := ana.jsonCall(t, "POST", "/api/recurring", body); r.status != 400 || r.json(t)["code"] != "bad_json" {
			t.Errorf("POST %q: %d %s", body, r.status, r.body)
		}
	}

	// A dollar subscription, converted once.
	r = ana.jsonCall(t, "POST", "/api/recurring", `{"name":"Netflix","amount":10,"currency":"USD","startedAt":"2025-01-01"}`)
	netflix := r.json(t)
	id := netflix["id"].(string)
	if netflix["amountBase"] != 8.0 || netflix["startedAt"] != 1735689600000.0 {
		t.Fatalf("usd: %s", r.body)
	}
	usd.usd = 2 // the rate moves
	if r := ana.jsonCall(t, "PATCH", "/api/recurring", `{"id":"`+id+`","name":"Netflix 4K","amount":10,"currency":"USD","startedAt":"2025-01-01"}`); r.status != 200 || r.body != `{"success":true}` {
		t.Fatalf("rename: %d %s", r.status, r.body)
	}
	list := ana.jsonCall(t, "GET", "/api/recurring", "")
	if !strings.Contains(list.body, `"name":"Netflix 4K","amount":10,"currency":"USD","amountBase":8,`) {
		t.Errorf("a rename re-priced it: %s", list.body)
	}
	ana.jsonCall(t, "PATCH", "/api/recurring", `{"id":"`+id+`","name":"Netflix 4K","amount":12,"currency":"USD"}`)
	list = ana.jsonCall(t, "GET", "/api/recurring", "")
	if !strings.Contains(list.body, `"amount":12,"currency":"USD","amountBase":6,`) {
		t.Errorf("a new amount is re-priced: %s", list.body)
	}

	if r := ana.jsonCall(t, "PATCH", "/api/recurring", `{"name":"x","amount":1}`); r.status != 400 ||
		!strings.HasSuffix(r.body, `"code":"missing_field","field":"id"}`) {
		t.Errorf("PATCH without id: %d %s", r.status, r.body)
	}
	if r := ana.jsonCall(t, "PATCH", "/api/recurring", `{"id":"nope","name":"x","amount":1}`); r.status != 404 {
		t.Errorf("PATCH unknown: %d %s", r.status, r.body)
	}
	bob := env.register(t, "Bob")
	if r := bob.jsonCall(t, "DELETE", "/api/recurring", `{"id":"`+id+`"}`); r.status != 404 {
		t.Errorf("bob deleting ana's: %d", r.status)
	}
	if r := ana.jsonCall(t, "DELETE", "/api/recurring", `{"id":""}`); r.status != 400 || r.json(t)["field"] != "id" {
		t.Errorf("DELETE empty id: %d %s", r.status, r.body)
	}
	if r := ana.jsonCall(t, "DELETE", "/api/recurring", `{"id":true}`); r.status != 500 || r.body != "" {
		t.Errorf("DELETE true id: %d %q", r.status, r.body)
	}

	exp := ana.jsonCall(t, "GET", "/api/recurring/export", "")
	if exp.status != 200 || exp.header.Get("Content-Type") != "text/csv; charset=utf-8" ||
		exp.header.Get("Content-Disposition") != `attachment; filename="recurring.csv"` ||
		!strings.HasPrefix(exp.body, "\uFEFF\"Name\",\"Amount\"") || !strings.Contains(exp.body, "\r\n\"Active\",2\r\n") {
		t.Errorf("export: %d %v %q", exp.status, exp.header, exp.body)
	}

	if r := ana.jsonCall(t, "DELETE", "/api/recurring", `{"id":"`+id+`"}`); r.status != 200 || r.body != `{"success":true}` {
		t.Errorf("DELETE: %d %s", r.status, r.body)
	}
}

// ─── Rates ──────────────────────────────────────────────────────────

func TestRatesRoute(t *testing.T) {
	frank := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"base":"EUR","rates":{"USD":1.1,"AUD":1.6}}`))
	}))
	defer frank.Close()
	svc := rates.New(rates.Options{Dir: t.TempDir(), Timeout: time.Second, BaseURL: frank.URL, Logger: log.New(io.Discard, "", 0)})
	env := newIntegEnv(t, Deps{Rates: &ratesDep{svc}})
	if r := (&integClient{env: env}).jsonCall(t, "GET", "/api/rates", ""); r.status != 401 {
		t.Errorf("signed out: %d", r.status)
	}
	ana := env.register(t, "Ana")
	r := ana.jsonCall(t, "GET", "/api/rates", "")
	if r.status != 200 || !strings.HasPrefix(r.body, `{"base":"EUR","rates":{"AUD":1.6,"USD":1.1},"fetchedAt":`) ||
		!strings.HasSuffix(r.body, `,"exact":true}`) {
		t.Errorf("rates: %d %s", r.status, r.body)
	}
	if c, err := env.srv.deps.Rates.Convert(context.Background(), 11, "USD", "EUR", 0); err != nil || c.Amount != 10 {
		t.Errorf("convert: %+v %v", c, err)
	}

	none := newIntegEnv(t, Deps{})
	bea := none.register(t, "Bea")
	if r := bea.jsonCall(t, "GET", "/api/rates", ""); r.status != 503 || r.json(t)["code"] != "rate_unavailable" {
		t.Errorf("no rates: %d %s", r.status, r.body)
	}
}

// ─── Push ───────────────────────────────────────────────────────────

func TestPushRoutes(t *testing.T) {
	env := newIntegEnv(t, Deps{})
	alice, bob := env.register(t, "Alice"), env.register(t, "Bob")
	if r := (&integClient{env: env}).jsonCall(t, "GET", "/api/push", ""); r.status != 401 {
		t.Errorf("signed out: %d", r.status)
	}
	keyed := alice.jsonCall(t, "GET", "/api/push", "").json(t)
	if len(keyed["publicKey"].(string)) <= 80 || keyed["subscribed"] != false {
		t.Errorf("key: %v", keyed)
	}
	endpoint := "https://push.example.com/abc"
	sub := `{"subscription":{"endpoint":"` + endpoint + `","keys":{"p256dh":"BOrq` + strings.Repeat("x", 83) + `","auth":"c2VjcmV0MTIzNDU2Nzg"}}}`
	if r := alice.jsonCall(t, "POST", "/api/push", sub); r.body != `{"subscribed":true}` {
		t.Errorf("subscribe: %d %s", r.status, r.body)
	}
	if r := alice.jsonCall(t, "GET", "/api/push?endpoint="+endpoint, ""); r.json(t)["subscribed"] != true {
		t.Errorf("subscribed: %s", r.body)
	}
	if r := bob.jsonCall(t, "GET", "/api/push?endpoint="+endpoint, ""); r.json(t)["subscribed"] != false {
		t.Errorf("bob: %s", r.body)
	}
	for _, body := range []string{`{"subscription":{}}`, `{"subscription":"x"}`, `{}`, `{"subscription":{"endpoint":"https://a.b/c","keys":[]}}`} {
		if r := alice.jsonCall(t, "POST", "/api/push", body); r.status != 400 || r.json(t)["code"] != "not_a_subscription" {
			t.Errorf("%s: %d %s", body, r.status, r.body)
		}
	}
	bad := strings.Replace(sub, endpoint, "https://127.0.0.1/push", 1)
	if r := alice.jsonCall(t, "POST", "/api/push", bad); r.status != 400 || r.json(t)["code"] != "bad_push_endpoint" {
		t.Errorf("loopback: %d %s", r.status, r.body)
	}
	bob.jsonCall(t, "DELETE", "/api/push", `{"endpoint":"`+endpoint+`"}`)
	if r := alice.jsonCall(t, "GET", "/api/push?endpoint="+endpoint, ""); r.json(t)["subscribed"] != true {
		t.Errorf("bob unsubscribed alice")
	}
	if r := alice.jsonCall(t, "DELETE", "/api/push", `{"endpoint":"`+endpoint+`"}`); r.body != `{"subscribed":false}` {
		t.Errorf("unsubscribe: %s", r.body)
	}
	if r := alice.jsonCall(t, "DELETE", "/api/push", `null`); r.status != 400 {
		t.Errorf("DELETE null: %d", r.status)
	}
}

// ─── Receipts ───────────────────────────────────────────────────────

func integPhotoJPEG(t *testing.T) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 90, 120))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	img.Set(1, 1, color.Black)
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func integMultipart(t *testing.T, field, filename string, data []byte) (io.Reader, string) {
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	h := textproto.MIMEHeader{}
	disposition := `form-data; name="` + field + `"`
	if filename != "" {
		disposition += `; filename="` + filename + `"`
	}
	h.Set("Content-Disposition", disposition)
	h.Set("Content-Type", "image/jpeg")
	part, _ := mw.CreatePart(h)
	_, _ = part.Write(data)
	_ = mw.Close()
	return &b, mw.FormDataContentType()
}

func (c *integClient) upload(t *testing.T, trip, query string, data []byte, filename string, headers map[string]string) integReply {
	t.Helper()
	body, ct := integMultipart(t, "photo", filename, data)
	h := map[string]string{"Content-Type": ct}
	for k, v := range headers {
		h[k] = v
	}
	return c.call(t, "POST", "/api/trips/"+trip+"/receipt"+query, body, h)
}

func TestReceiptRoutes(t *testing.T) {
	env := newIntegEnv(t, Deps{})
	ana := env.register(t, "Ana")
	trip := env.trip(t, ana)
	photo := integPhotoJPEG(t)

	if r := ana.upload(t, trip, "", photo, "t.jpg", map[string]string{"Origin": "https://evil.example.com", "Sec-Fetch-Site": "same-site"}); r.status != 403 {
		t.Errorf("cross-origin: %d", r.status)
	}
	r := ana.upload(t, trip, "", photo, "ticket.jpg", nil)
	if r.status != 200 {
		t.Fatalf("upload: %d %s", r.status, r.body)
	}
	got := r.json(t)
	name := got["receipt"].(string)
	if !strings.HasSuffix(r.body, `"fields":{"merchant":"Bar Pepe","total":12.5,"currency":"EUR","category":"food"}}`) || env.ollama.calls != 1 {
		t.Errorf("upload body: %s (%d calls)", r.body, env.ollama.calls)
	}
	onDisk, err := os.ReadFile(filepath.Join(env.dataDir, "receipts", trip, name))
	if err != nil || float64(len(onDisk)) != got["bytes"] {
		t.Fatalf("on disk: %v", err)
	}

	r = ana.call(t, "GET", "/api/trips/"+trip+"/receipt?file="+name, nil, nil)
	if r.status != 200 || r.body != string(onDisk) || r.header.Get("Content-Type") != "image/jpeg" ||
		r.header.Get("Cache-Control") != "private, max-age=31536000, immutable" {
		t.Errorf("serve: %d %v", r.status, r.header)
	}
	if r := ana.call(t, "GET", "/api/trips/"+trip+"/receipt", nil, nil); r.status != 400 || r.json(t)["code"] != "no_file" {
		t.Errorf("no file: %d %s", r.status, r.body)
	}
	for _, crafted := range []string{"../../../etc/passwd", "..%2f..%2fsecret.jpg", "not-a-filename", "0123456789abcdef.jpg"} {
		if r := ana.call(t, "GET", "/api/trips/"+trip+"/receipt?file="+crafted, nil, nil); r.status != 404 {
			t.Errorf("%s: %d", crafted, r.status)
		}
	}
	stranger := env.register(t, "Nadie")
	if r := stranger.call(t, "GET", "/api/trips/"+trip+"/receipt?file="+name, nil, nil); r.status != 404 {
		t.Errorf("stranger: %d", r.status)
	}

	if r := ana.upload(t, trip, "?scan=false", photo, "t.jpg", nil); r.status != 200 || !strings.HasSuffix(r.body, `"fields":null}`) || env.ollama.calls != 1 {
		t.Errorf("scan=false: %s (%d calls)", r.body, env.ollama.calls)
	}
	env.ollama.reply = `{"error":"model not found"}`
	if r := ana.upload(t, trip, "", photo, "t.jpg", nil); r.status != 200 || !strings.HasSuffix(r.body, `"fields":null}`) {
		t.Errorf("broken model: %s", r.body)
	}
	for name, data := range map[string][]byte{"html": []byte("<script>alert(1)</script>"), "empty": {}} {
		if r := ana.upload(t, trip, "", data, "evil.jpg", nil); r.status != 400 || r.json(t)["code"] != "not_an_image" {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}
	if r := ana.upload(t, trip, "", photo, "", nil); r.status != 400 {
		t.Errorf("a field that is not a file: %d", r.status)
	}
	if r := ana.call(t, "POST", "/api/trips/"+trip+"/receipt", strings.NewReader("{}"), nil); r.status != 400 || r.json(t)["code"] != "not_an_image" {
		t.Errorf("JSON body: %d %s", r.status, r.body)
	}
	huge := bytes.Repeat([]byte{1}, 13*1024*1024)
	if r := ana.upload(t, trip, "", huge, "big.jpg", nil); r.status != 413 || r.json(t)["code"] != "photo_too_large" {
		t.Errorf("huge: %d %s", r.status, r.body)
	}
	// Without a Content-Length the limit still holds.
	body, ct := integMultipart(t, "photo", "big.jpg", huge)
	req, _ := http.NewRequest("POST", env.ts.URL+"/api/trips/"+trip+"/receipt", io.NopCloser(body))
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Cookie", ana.cookie)
	req.ContentLength = -1
	res, err := http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != 413 {
		t.Errorf("chunked huge: %v %v", res.StatusCode, err)
	}
	if res != nil {
		res.Body.Close()
	}
	if r := ana.upload(t, "not-a-trip", "", photo, "t.jpg", nil); r.status != 400 || r.json(t)["code"] != "bad_trip_id" {
		t.Errorf("bad trip: %d %s", r.status, r.body)
	}

	// The photo of a deleted expense goes with it.
	if err := env.srv.deps.Receipts.Delete(context.Background(), trip, name); err != nil {
		t.Error(err)
	}
}

func TestBackgroundStops(t *testing.T) {
	env := newIntegEnv(t, Deps{})
	ctx, cancel := context.WithCancel(context.Background())
	bg := env.srv.StartBackground(ctx)
	cancel()
	select {
	case <-bg:
	case <-time.After(3 * time.Second):
		t.Fatal("background work did not stop")
	}
}
