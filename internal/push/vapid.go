package push

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"strings"
	"time"
)

// vapidExpiry is web-push's DEFAULT_EXPIRATION_SECONDS: 12 hours.
const vapidExpiry = 12 * time.Hour

// vapidKey is the instance's VAPID pair as stored in app_settings
// (base64url without padding: 65 bytes uncompressed public, 32 bytes
// private), parsed for signing.
type vapidKey struct {
	publicB64 string
	private   *ecdsa.PrivateKey
}

// parseVAPID checks the stored pair the way web-push validates it before
// sending (65 and 32 bytes) and that the private half matches the public one.
func parseVAPID(publicB64, privateB64 string) (*vapidKey, error) {
	pub, err := decodeB64URL(publicB64)
	if err != nil || len(pub) != 65 {
		return nil, errors.New("Vapid public key should be 65 bytes long when decoded.")
	}
	raw, err := decodeB64URL(privateB64)
	if err != nil || len(raw) != 32 {
		return nil, errors.New("Vapid private key should be 32 bytes long when decoded.")
	}
	priv, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
	if err != nil {
		return nil, err
	}
	derived, err := priv.PublicKey.Bytes()
	if err != nil || string(derived) != string(pub) {
		return nil, errors.New("the VAPID public key does not match the private key")
	}
	return &vapidKey{publicB64: publicB64, private: priv}, nil
}

// audience is web-push's `protocol + '//' + host` of the endpoint: the
// origin of the push service, port included when written.
func audience(endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	if u.Scheme == "" || u.Host == "" {
		return "", errors.New("VAPID audience is not a url")
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host), nil
}

// vapidJWT is the ES256 JWT web-push signs: header {"typ":"JWT","alg":"ES256"},
// claims {"aud","exp","sub"} in that order, signature r || s (32 bytes each).
func vapidJWT(key *ecdsa.PrivateKey, aud, subject string, exp int64, random io.Reader) (string, error) {
	header := encodeB64URL([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, err := json.Marshal(struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub"`
	}{aud, exp, subject})
	if err != nil {
		return "", err
	}
	signingInput := header + "." + encodeB64URL(claims)
	digest := sha256.Sum256([]byte(signingInput))
	r, s, err := ecdsa.Sign(random, key, digest[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return signingInput + "." + encodeB64URL(sig), nil
}

// authorization is the header web-push sends for aes128gcm:
// `vapid t=<jwt>, k=<public key>`.
func (k *vapidKey) authorization(endpoint, subject string, now time.Time) (string, error) {
	aud, err := audience(endpoint)
	if err != nil {
		return "", err
	}
	jwt, err := vapidJWT(k.private, aud, subject, now.Add(vapidExpiry).Unix(), rand.Reader)
	if err != nil {
		return "", err
	}
	return "vapid t=" + jwt + ", k=" + k.publicB64, nil
}
