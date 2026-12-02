package push

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

// recordSize is the rs of the aes128gcm header: 4096, http_ece's default.
const recordSize = 4096

// decodeB64URL reads base64url the way Buffer.from(s, "base64url") does in
// practice: padding optional, and the standard alphabet's + and / accepted.
func decodeB64URL(s string) ([]byte, error) {
	s = strings.TrimRight(s, "=")
	s = strings.NewReplacer("+", "-", "/", "_").Replace(s)
	return base64.RawURLEncoding.DecodeString(s)
}

func encodeB64URL(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// hmacSHA256 is HMAC-SHA-256(key, data...).
func hmacSHA256(key []byte, data ...[]byte) []byte {
	m := hmac.New(sha256.New, key)
	for _, d := range data {
		m.Write(d)
	}
	return m.Sum(nil)
}

// keyMaterial are the values RFC 8291 §3.3–3.4 and RFC 8188 §2.2 derive.
type keyMaterial struct {
	ecdhSecret, prkKey, ikm, prk, cek, nonce []byte
}

// derive is the key schedule of RFC 8291 (HKDF written out: each Expand is a
// single block of HMAC, since no output is longer than 32 bytes).
func derive(asPrivate *ecdh.PrivateKey, uaPublic *ecdh.PublicKey, authSecret, salt []byte) (keyMaterial, error) {
	var k keyMaterial
	secret, err := asPrivate.ECDH(uaPublic)
	if err != nil {
		return k, err
	}
	k.ecdhSecret = secret
	// PRK_key = HMAC-SHA-256(auth_secret, ecdh_secret)
	k.prkKey = hmacSHA256(authSecret, secret)
	// key_info = "WebPush: info" || 0x00 || ua_public || as_public
	keyInfo := append([]byte("WebPush: info\x00"), uaPublic.Bytes()...)
	keyInfo = append(keyInfo, asPrivate.PublicKey().Bytes()...)
	// IKM = HMAC-SHA-256(PRK_key, key_info || 0x01)
	k.ikm = hmacSHA256(k.prkKey, keyInfo, []byte{1})
	// PRK = HMAC-SHA-256(salt, IKM)
	k.prk = hmacSHA256(salt, k.ikm)
	// CEK = HMAC-SHA-256(PRK, "Content-Encoding: aes128gcm" || 0x00 || 0x01)[:16]
	k.cek = hmacSHA256(k.prk, []byte("Content-Encoding: aes128gcm\x00\x01"))[:16]
	// NONCE = HMAC-SHA-256(PRK, "Content-Encoding: nonce" || 0x00 || 0x01)[:12]
	k.nonce = hmacSHA256(k.prk, []byte("Content-Encoding: nonce\x00\x01"))[:12]
	return k, nil
}

// encrypt is the aes128gcm body of RFC 8291 / RFC 8188 for one record, the
// way http_ece builds it for web-push: salt (16) || rs (4) || idlen (1) ||
// keyid (the server's ephemeral public key, 65) || AES-128-GCM(plaintext ||
// 0x02). No padding.
func encrypt(plaintext, uaPublicRaw, authSecret []byte, asPrivate *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	if len(salt) != 16 {
		return nil, errors.New("the salt must be 16 bytes")
	}
	if len(uaPublicRaw) != 65 {
		return nil, errors.New("the subscription p256dh value should be 65 bytes long")
	}
	if len(authSecret) < 16 {
		return nil, errors.New("the subscription auth key should be at least 16 bytes long")
	}
	// One record: 16 bytes of tag and one of delimiter must fit in rs.
	if len(plaintext) > recordSize-17 {
		return nil, fmt.Errorf("payload of %d bytes does not fit one record", len(plaintext))
	}
	uaPublic, err := ecdh.P256().NewPublicKey(uaPublicRaw)
	if err != nil {
		return nil, fmt.Errorf("the subscription p256dh value is not a P-256 point: %w", err)
	}
	k, err := derive(asPrivate, uaPublic, authSecret, salt)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(k.cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	asPublic := asPrivate.PublicKey().Bytes()
	out := make([]byte, 0, 16+4+1+len(asPublic)+len(plaintext)+1+gcm.Overhead())
	out = append(out, salt...)
	out = binary.BigEndian.AppendUint32(out, recordSize)
	out = append(out, byte(len(asPublic)))
	out = append(out, asPublic...)
	record := append(append([]byte{}, plaintext...), 0x02)
	// The nonce of record 0 is NONCE XOR 0, i.e. NONCE.
	return gcm.Seal(out, k.nonce, record, nil), nil
}
