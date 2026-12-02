package push

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ulzuhan/tabup/internal/db"
)

func b64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := decodeB64URL(s)
	if err != nil {
		t.Fatalf("%s: %v", s, err)
	}
	return b
}

// RFC 8291 §5 and Appendix A: "When I grow up, I want to be a watermelon".
func TestRFC8291Vectors(t *testing.T) {
	asPriv, err := ecdh.P256().NewPrivateKey(b64(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	uaPriv, err := ecdh.P256().NewPrivateKey(b64(t, "q1dXpw3UpT5VOmu_cf_v6ih07Aems3njxI-JWgLcM94"))
	if err != nil {
		t.Fatal(err)
	}
	if got := encodeB64URL(asPriv.PublicKey().Bytes()); got != "BP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A8" {
		t.Fatalf("as_public = %s", got)
	}
	uaPublic := b64(t, "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4")
	if !bytes.Equal(uaPriv.PublicKey().Bytes(), uaPublic) {
		t.Fatal("ua_public does not match ua_private")
	}
	authSecret := b64(t, "BTBZMqHH6r4Tts7J_aSIgg")
	salt := b64(t, "DGv6ra1nlYgDCS1FRnbzlw")

	ua, _ := ecdh.P256().NewPublicKey(uaPublic)
	k, err := derive(asPriv, ua, authSecret, salt)
	if err != nil {
		t.Fatal(err)
	}
	for name, pair := range map[string][2]string{
		"ecdh_secret": {encodeB64URL(k.ecdhSecret), "kyrL1jIIOHEzg3sM2ZWRHDRB62YACZhhSlknJ672kSs"},
		"PRK_key":     {encodeB64URL(k.prkKey), "Snr3JMxaHVDXHWJn5wdC52WjpCtd2EIEGBykDcZW32k"},
		"IKM":         {encodeB64URL(k.ikm), "S4lYMb_L0FxCeq0WhDx813KgSYqU26kOyzWUdsXYyrg"},
		"PRK":         {encodeB64URL(k.prk), "09_eUZGrsvxChDCGRCdkLiDXrReGOEVeSCdCcPBSJSc"},
		"CEK":         {encodeB64URL(k.cek), "oIhVW04MRdy2XN9CiKLxTg"},
		"NONCE":       {encodeB64URL(k.nonce), "4h_95klXJ5E_qnoN"},
	} {
		if pair[0] != pair[1] {
			t.Errorf("%s = %s, want %s", name, pair[0], pair[1])
		}
	}

	body, err := encrypt([]byte("When I grow up, I want to be a watermelon"), uaPublic, authSecret, asPriv, salt)
	if err != nil {
		t.Fatal(err)
	}
	header := b64(t, "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A8")
	ciphertext := b64(t, "8pfeW0KbunFT06SuDKoJH9Ql87S1QUrdirN6GcG7sFz1y1sqLgVi1VhjVkHsUoEsbI_0LpXMuGvnzQ")
	if want := append(header, ciphertext...); !bytes.Equal(body, want) {
		t.Fatalf("body = %s\nwant   %s", encodeB64URL(body), encodeB64URL(want))
	}
	// And byte for byte what Node's http_ece produced for the same inputs.
	if got := encodeB64URL(body); got != "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN" {
		t.Errorf("differs from http_ece: %s", got)
	}

	plain, err := decryptForTest(body, uaPriv, authSecret)
	if err != nil || string(plain) != "When I grow up, I want to be a watermelon" {
		t.Fatalf("round trip: %q %v", plain, err)
	}
}

// decryptForTest is the browser's side of RFC 8291, for round trips.
func decryptForTest(body []byte, uaPriv *ecdh.PrivateKey, authSecret []byte) ([]byte, error) {
	salt := body[:16]
	rs := binary.BigEndian.Uint32(body[16:20])
	idlen := int(body[20])
	asPublic, err := ecdh.P256().NewPublicKey(body[21 : 21+idlen])
	if err != nil {
		return nil, err
	}
	if rs != recordSize {
		return nil, io.ErrUnexpectedEOF
	}
	// derive() needs the sender's private key; recompute from the receiver's side.
	secret, err := uaPriv.ECDH(asPublic)
	if err != nil {
		return nil, err
	}
	prkKey := hmacSHA256(authSecret, secret)
	info := append([]byte("WebPush: info\x00"), uaPriv.PublicKey().Bytes()...)
	info = append(info, asPublic.Bytes()...)
	ikm := hmacSHA256(prkKey, info, []byte{1})
	prk := hmacSHA256(salt, ikm)
	cek := hmacSHA256(prk, []byte("Content-Encoding: aes128gcm\x00\x01"))[:16]
	nonce := hmacSHA256(prk, []byte("Content-Encoding: nonce\x00\x01"))[:12]
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, body[21+idlen:], nil)
	if err != nil {
		return nil, err
	}
	if len(plain) == 0 || plain[len(plain)-1] != 2 {
		return nil, io.ErrUnexpectedEOF
	}
	return plain[:len(plain)-1], nil
}

func TestEncryptRefusesBadSubscriptions(t *testing.T) {
	as, _ := ecdh.P256().GenerateKey(rand.Reader)
	salt := make([]byte, 16)
	// The suite's subscription: right length, not a curve point.
	fake := b64(t, "BOrq"+strings.Repeat("x", 83))
	if _, err := encrypt([]byte("{}"), fake, make([]byte, 16), as, salt); err == nil {
		t.Error("accepted a p256dh that is not a point")
	}
	if _, err := encrypt([]byte("{}"), as.PublicKey().Bytes(), make([]byte, 8), as, salt); err == nil {
		t.Error("accepted a short auth secret")
	}
}

func verifyJWT(t *testing.T, jwt string, pub *ecdsa.PublicKey) (header, claims map[string]any) {
	t.Helper()
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		t.Fatalf("jwt: %q", jwt)
	}
	sig := b64(t, parts[2])
	if len(sig) != 64 {
		t.Fatalf("signature of %d bytes", len(sig))
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	r, s := new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])
	if !ecdsa.Verify(pub, digest[:], r, s) {
		t.Fatal("ES256 signature does not verify")
	}
	_ = json.Unmarshal(b64(t, parts[0]), &header)
	_ = json.Unmarshal(b64(t, parts[1]), &claims)
	if string(b64(t, parts[0])) != `{"typ":"JWT","alg":"ES256"}` {
		t.Errorf("header %s", b64(t, parts[0]))
	}
	return header, claims
}

func TestVAPIDAuthorization(t *testing.T) {
	pub, priv, err := GenerateVAPIDKeys()
	if err != nil {
		t.Fatal(err)
	}
	if len(b64(t, pub)) != 65 || len(b64(t, priv)) != 32 || strings.ContainsAny(pub+priv, "=+/") {
		t.Fatalf("key encoding: %s %s", pub, priv)
	}
	key, err := parseVAPID(pub, priv)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	auth, err := key.authorization("https://Fcm.googleapis.com:443/fcm/send/abc?x=1", "mailto:tabup@localhost", now)
	if err != nil {
		t.Fatal(err)
	}
	jwt, k, ok := strings.Cut(strings.TrimPrefix(auth, "vapid t="), ", k=")
	if !ok || !strings.HasPrefix(auth, "vapid t=") || k != pub {
		t.Fatalf("authorization: %q", auth)
	}
	x, y := elliptic.Unmarshal(elliptic.P256(), b64(t, pub)) //nolint:staticcheck // only to build the verifier
	_, claims := verifyJWT(t, jwt, &ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y})
	if claims["aud"] != "https://fcm.googleapis.com:443" || claims["sub"] != "mailto:tabup@localhost" ||
		claims["exp"] != float64(now.Unix()+12*3600) {
		t.Errorf("claims: %v", claims)
	}
	raw := strings.Split(jwt, ".")[1]
	if got := string(b64(t, raw)); !strings.HasPrefix(got, `{"aud":`) || !strings.Contains(got, `,"exp":`) {
		t.Errorf("claim order: %s", got)
	}

	if _, err := parseVAPID(pub, encodeB64URL(make([]byte, 31))); err == nil {
		t.Error("accepted a short private key")
	}
	_, other, _ := GenerateVAPIDKeys()
	if _, err := parseVAPID(pub, other); err == nil {
		t.Error("accepted a private key of another pair")
	}
}

func TestEndpointProblem(t *testing.T) {
	refused := map[string]string{
		"https://127.0.0.1/push":     "host_is_an_ip",
		"https://localhost/push":     "host_is_local",
		"https://nas/push":           "host_is_internal",
		"https://192.168.1.10/push":  "host_is_an_ip",
		"https://[::1]:9000/push":    "host_is_an_ip",
		"http://push.example.com/x":  "not_https",
		"no-es-una-url":              "not_a_url",
		"":                           "not_a_url",
		"https://printer.local/x":    "host_is_local",
		"https://a.localhost/x":      "host_is_local",
		"https://127.1/x":            "host_is_an_ip",
		"https://0x7f.1/x":           "host_is_an_ip",
		"https://LOCALHOST/x":        "host_is_local",
		"https://local%68ost/x":      "not_a_url", // Go refuses escapes in a host
		"https://push.example.123/x": "host_is_an_ip",
		"https://ｌｏｃａｌｈｏｓｔ.com/x":    "not_a_url",
	}
	for endpoint, want := range refused {
		if got := EndpointProblem(endpoint); got != want {
			t.Errorf("%q: %q, want %q", endpoint, got, want)
		}
	}
	for _, endpoint := range []string{
		"https://fcm.googleapis.com/fcm/send/eBc1",
		"https://updates.push.services.mozilla.com/wpush/v2/gAAAA",
		"https://web.push.apple.com/QBCD",
		"https://wns2-par02p.notify.windows.com/w/?token=Ab",
		"https://push.example.com/abc",
		"HTTPS://push.example.com.:8443/abc",
	} {
		if got := EndpointProblem(endpoint); got != "" {
			t.Errorf("%q refused: %s", endpoint, got)
		}
	}
}

// ─── The service against a database and a fake push service ────────

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	sqlDB, err := db.Open(filepath.Join(t.TempDir(), "tabup.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	if err := db.Migrate(context.Background(), sqlDB, nil); err != nil {
		t.Fatal(err)
	}
	return sqlDB
}

func addUser(t *testing.T, sqlDB *sql.DB, id string) {
	t.Helper()
	if _, err := sqlDB.Exec(`INSERT INTO users (id, email, name, password_hash, created_at) VALUES (?, ?, ?, 'x', 0)`,
		id, id+"@example.com", id); err != nil {
		t.Fatal(err)
	}
}

func TestKeysAreGeneratedOnceAndKept(t *testing.T) {
	sqlDB := openDB(t)
	s := New(sqlDB, Options{})
	a, err := s.PublicKey(context.Background())
	if err != nil || len(a) < 80 {
		t.Fatalf("public key %q %v", a, err)
	}
	b, _ := New(sqlDB, Options{}).PublicKey(context.Background())
	if a != b {
		t.Fatal("the key changed")
	}
	var n int
	_ = sqlDB.QueryRow(`SELECT COUNT(*) FROM app_settings WHERE key LIKE 'vapid_%'`).Scan(&n)
	if n != 2 {
		t.Fatalf("%d rows", n)
	}
}

func TestSubscriptionsAreScopedToTheirAccount(t *testing.T) {
	sqlDB := openDB(t)
	addUser(t, sqlDB, "ana")
	addUser(t, sqlDB, "bob")
	s := New(sqlDB, Options{})
	ctx := context.Background()
	if err := s.Save(ctx, "ana", "https://push.example.com/1", "p", "a"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.IsSubscribed(ctx, "ana", "https://push.example.com/1"); !ok {
		t.Error("not subscribed")
	}
	if ok, _ := s.IsSubscribed(ctx, "bob", "https://push.example.com/1"); ok {
		t.Error("bob sees ana's browser")
	}
	_ = s.Remove(ctx, "https://push.example.com/1", "bob")
	if ok, _ := s.IsSubscribed(ctx, "ana", "https://push.example.com/1"); !ok {
		t.Error("bob removed ana's browser")
	}
	// The same browser re-subscribed by another account becomes theirs.
	_ = s.Save(ctx, "bob", "https://push.example.com/1", "p2", "a2")
	if ok, _ := s.IsSubscribed(ctx, "bob", "https://push.example.com/1"); !ok {
		t.Error("not moved to bob")
	}
}

type received struct {
	path    string
	header  http.Header
	payload []byte
}

func TestNotifyDeliversHonoursPreferencesAndForgetsGoneBrowsers(t *testing.T) {
	sqlDB := openDB(t)
	for _, id := range []string{"ana", "bob", "cris"} {
		addUser(t, sqlDB, id)
	}
	// bob does not want to hear about expenses.
	if _, err := sqlDB.Exec(`UPDATE users SET notify_expenses = 0 WHERE id = 'bob'`); err != nil {
		t.Fatal(err)
	}

	browsers := map[string]*ecdh.PrivateKey{}
	auth := map[string][]byte{}
	var mu sync.Mutex
	var got []received
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		name := strings.TrimPrefix(r.URL.Path, "/")
		mu.Lock()
		defer mu.Unlock()
		if name == "cris" {
			w.WriteHeader(http.StatusGone)
			return
		}
		plain, err := decryptForTest(body, browsers[name], auth[name])
		if err != nil {
			t.Errorf("%s could not decrypt: %v", name, err)
		}
		got = append(got, received{name, r.Header.Clone(), plain})
		w.WriteHeader(http.StatusCreated)
	}))
	defer ts.Close()

	client := ts.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	s := New(sqlDB, Options{Client: client, Logger: log.New(io.Discard, "", 0)})
	ctx := context.Background()
	for _, id := range []string{"ana", "bob", "cris"} {
		key, _ := ecdh.P256().GenerateKey(rand.Reader)
		secret := make([]byte, 16)
		_, _ = rand.Read(secret)
		browsers[id], auth[id] = key, secret
		if err := s.Save(ctx, id, ts.URL+"/"+id, encodeB64URL(key.PublicKey().Bytes()), encodeB64URL(secret)); err != nil {
			t.Fatal(err)
		}
	}

	n := Notification{Action: "expense", Trip: "Roma <3", Actor: "Dani", Subject: "Cena & vino", URL: "/trip/abc"}
	s.Notify([]string{"ana", "bob", "cris"}, n)
	s.Drain(5 * time.Second)

	if len(got) != 1 || got[0].path != "ana" {
		t.Fatalf("delivered to %+v", got)
	}
	if want := `{"action":"expense","trip":"Roma <3","actor":"Dani","subject":"Cena & vino","url":"/trip/abc"}`; string(got[0].payload) != want {
		t.Errorf("payload %s", got[0].payload)
	}
	h := got[0].header
	if h.Get("TTL") != "86400" || h.Get("Content-Encoding") != "aes128gcm" ||
		h.Get("Content-Type") != "application/octet-stream" || h.Get("Urgency") != "normal" ||
		!strings.HasPrefix(h.Get("Authorization"), "vapid t=") {
		t.Errorf("headers: %v", h)
	}
	pub, _ := s.PublicKey(ctx)
	if !strings.HasSuffix(h.Get("Authorization"), ", k="+pub) {
		t.Errorf("authorization does not carry the stored key")
	}
	// The 410 removed cris's browser, whoever it belonged to.
	if ok, _ := s.IsSubscribed(ctx, "cris", ts.URL+"/cris"); ok {
		t.Error("a gone browser was kept")
	}

	// `joined` cannot be switched off.
	got = nil
	s.Notify([]string{"bob"}, Notification{Action: "joined", Trip: "Roma", Actor: "Bob", URL: "/trip/abc"})
	s.Drain(5 * time.Second)
	if len(got) != 1 || got[0].path != "bob" {
		t.Fatalf("joined: %+v", got)
	}
}

func TestDefaultClientRefusesInternalAddresses(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("the request reached a loopback server")
	}))
	defer ts.Close()
	res, err := DefaultClient().Get(ts.URL)
	if err == nil {
		res.Body.Close()
		t.Fatal("connected to loopback")
	}
}
