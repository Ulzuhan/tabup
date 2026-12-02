package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/scrypt"
)

// One of OWASP's equivalent minimum scrypt profiles: N=2^15, r=8, p=3.
const (
	scryptN      = 32768
	scryptR      = 8
	scryptP      = 3
	scryptMaxMem = 64 * 1024 * 1024
	keyLength    = 64
)

// currentPrefix is what a hash made with today's parameters starts with;
// anything else is rehashed after a successful login.
var currentPrefix = fmt.Sprintf("scrypt$%d$%d$%d$", scryptN, scryptR, scryptP)

// acquire takes one of the scrypt slots. Each derivation holds 32 MiB for its
// whole run; without a bound, a burst of logins is a burst of memory.
func (s *Service) acquire(ctx context.Context) error {
	select {
	case s.hashSem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) release() { <-s.hashSem }

func (s *Service) derive(ctx context.Context, password, salt []byte, n, r, p, keyLen int) ([]byte, error) {
	if err := s.acquire(ctx); err != nil {
		return nil, err
	}
	defer s.release()
	return scrypt.Key(password, salt, n, r, p, keyLen)
}

// HashPassword is hashPassword(): a fresh 16-byte salt and today's cost.
func (s *Service) HashPassword(ctx context.Context, password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := s.derive(ctx, []byte(password), salt, scryptN, scryptR, scryptP, keyLength)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("scrypt$%d$%d$%d$%s$%s", scryptN, scryptR, scryptP,
		hex.EncodeToString(salt), hex.EncodeToString(key)), nil
}

// VerifyPassword is verifyPassword(): the cost comes out of the stored string,
// so raising it later does not lock out older accounts. Anything malformed,
// including the `oidc$...` placeholder of provider accounts, is false.
func (s *Service) VerifyPassword(ctx context.Context, password, stored string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 6 || parts[0] != "scrypt" {
		return false
	}
	n, err1 := strconv.Atoi(parts[1])
	r, err2 := strconv.Atoi(parts[2])
	p, err3 := strconv.Atoi(parts[3])
	if err1 != nil || err2 != nil || err3 != nil || n <= 1 || r <= 0 || p <= 0 {
		return false
	}
	// Node refuses parameters that need more than maxmem (OpenSSL counts
	// 128·r·(N+2) for V plus 128·r·p for B).
	if 128*int64(r)*(int64(n)+2)+128*int64(r)*int64(p) > scryptMaxMem {
		return false
	}
	salt, err := hex.DecodeString(parts[4])
	if err != nil {
		return false
	}
	expected, err := hex.DecodeString(parts[5])
	if err != nil || len(expected) == 0 {
		return false
	}
	key, err := s.derive(ctx, []byte(password), salt, n, r, p, len(expected))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(key, expected) == 1
}
