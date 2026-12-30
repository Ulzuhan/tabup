// Package auth is src/lib/auth.ts: accounts, password hashing, sessions, the
// login throttle, the registration policy and approvals.
//
// Everything that lands in the database is in Node's format, so a session or
// a password set by one server works on the other:
//
//   - passwords: scrypt$32768$8$3$<salt hex>$<key hex>, 16-byte salt, 64-byte key;
//   - sessions: the cookie `tabup_session` holds 32 random bytes in base64url,
//     and the `sessions` row holds the sha256 hex of that string;
//   - timestamps in milliseconds, booleans 0/1, ids 32 hex.
package auth

import (
	"database/sql"
	"time"

	"github.com/Ulzuhan/tabup/internal/config"
	"github.com/Ulzuhan/tabup/internal/sessioncheck"
)

// SessionCookie is the cookie name, shared with the Node server.
const SessionCookie = "tabup_session"

// Options are the settings auth reads from the configuration.
type Options struct {
	SessionCheck *sessioncheck.Client
	// SessionTTL is how long a session lives (config.SessionTTL).
	SessionTTL time.Duration
	// SecureCookies marks the session cookie Secure (NODE_ENV=production).
	SecureCookies bool
	// Registration is the registration mode.
	Registration config.RegistrationMode
	// OIDCConfigured: with a provider nobody is an admin (isAdmin).
	OIDCConfigured bool
	// HashConcurrency bounds simultaneous scrypt computations. Each one holds
	// 32 MiB; 0 means 4, which is what libuv's thread pool gave Node.
	HashConcurrency int
}

// Service is the account and session store.
type Service struct {
	db       *sql.DB
	opts     Options
	now      func() time.Time
	hashSem  chan struct{}
	throttle *throttle
}

// New returns a Service over sqlDB.
func New(sqlDB *sql.DB, opts Options) *Service {
	if opts.SessionTTL <= 0 {
		opts.SessionTTL = 12 * time.Hour
	}
	if opts.HashConcurrency <= 0 {
		opts.HashConcurrency = 4
	}
	if opts.Registration == "" {
		opts.Registration = config.RegistrationClosed
	}
	s := &Service{
		db:      sqlDB,
		opts:    opts,
		now:     time.Now,
		hashSem: make(chan struct{}, opts.HashConcurrency),
	}
	s.throttle = newThrottle(s.nowMS)
	return s
}

// SetClock replaces the clock. For tests.
func (s *Service) SetClock(now func() time.Time) { s.now = now }

func (s *Service) nowMS() int64 { return s.now().UnixMilli() }

// DB is the database the service uses, for callers that need to join on
// users in their own queries.
func (s *Service) DB() *sql.DB { return s.db }

// Options returns the settings the service was built with.
func (s *Service) Options() Options { return s.opts }
