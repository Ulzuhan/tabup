package auth

import (
	"net"
	"net/http"
	"strings"
	"sync"

	"github.com/Ulzuhan/tabup/internal/jsstr"
)

// The login throttle: an in-process attempt counter, enough for the single
// instance this deployment is. Keys are free-form ("<ip>:login",
// "account:<email>", "<ip or local>:register", "<ip or local>:reset").
const (
	maxAttempts = 10
	windowMS    = 15 * 60 * 1000
)

type attempt struct {
	count   int
	resetAt int64
}

type throttle struct {
	mu      sync.Mutex
	entries map[string]*attempt
	now     func() int64
}

func newThrottle(now func() int64) *throttle {
	return &throttle{entries: map[string]*attempt{}, now: now}
}

// TooManyAttempts is tooManyAttempts(key).
func (s *Service) TooManyAttempts(key string) bool {
	t := s.throttle
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.entries[key]
	if e == nil || e.resetAt < t.now() {
		return false
	}
	return e.count >= maxAttempts
}

// RecordAttempt is recordAttempt(key).
func (s *Service) RecordAttempt(key string) {
	t := s.throttle
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	e := t.entries[key]
	if e == nil || e.resetAt < now {
		t.entries[key] = &attempt{count: 1, resetAt: now + windowMS}
		return
	}
	e.count++

	// Bounded cleanup so a stream of distinct keys cannot grow this forever.
	if len(t.entries) > 10_000 {
		for k, v := range t.entries {
			if v.resetAt < now {
				delete(t.entries, k)
			}
		}
	}
}

// ClearAttempts is clearAttempts(key).
func (s *Service) ClearAttempts(key string) {
	t := s.throttle
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.entries, key)
}

// ClientKey is clientKey(request, suffix): the caller's address, or "local"
// for everybody the server cannot tell apart.
func ClientKey(r *http.Request, suffix string) string {
	addr := ClientAddress(r)
	if addr == "" {
		addr = "local"
	}
	return addr + ":" + suffix
}

// ClientAddress is clientAddress(): CF-Connecting-IP, then X-Real-IP, then the
// first X-Forwarded-For entry, then (as Next's server did by filling in
// X-Forwarded-For when it was missing) the socket's address. A loopback
// address identifies nobody — it means "something on this machine", usually
// the proxy — so it is "" like no address at all.
func ClientAddress(r *http.Request) string {
	raw := jsstr.Trim(headerJoined(r, "Cf-Connecting-Ip"))
	if raw == "" {
		raw = jsstr.Trim(headerJoined(r, "X-Real-Ip"))
	}
	if raw == "" {
		xff, present := r.Header["X-Forwarded-For"]
		if present {
			first, _, _ := strings.Cut(strings.Join(xff, ", "), ",")
			raw = jsstr.Trim(first)
		} else {
			raw = remoteHost(r.RemoteAddr)
		}
	}
	if raw == "" {
		return ""
	}
	clean := strings.TrimPrefix(raw, "::ffff:")
	if clean == "127.0.0.1" || clean == "::1" || clean == "localhost" {
		return ""
	}
	return clean
}

// headerJoined is Headers.get(): every value of the header joined by ", ".
func headerJoined(r *http.Request, name string) string {
	return strings.Join(r.Header.Values(name), ", ")
}

func remoteHost(remoteAddr string) string {
	if remoteAddr == "" {
		return ""
	}
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return remoteAddr
	}
	return host
}
