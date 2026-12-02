package auth

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/Ulzuhan/tabup/internal/apierr"
	"github.com/Ulzuhan/tabup/internal/db"
	"github.com/Ulzuhan/tabup/internal/jsstr"
	"github.com/Ulzuhan/tabup/internal/model"
)

// User is a row of `users` (UserRow in the TypeScript).
type User struct {
	ID                string
	Email             string
	Name              string
	PasswordHash      string
	CreatedAt         int64
	Plan              string
	Role              string
	ApprovedAt        *int64
	OIDCSub           *string
	Emoji             *string
	DefaultCurrency   string
	PayTo             *string
	NotifyExpenses    bool
	NotifyComments    bool
	NotifySettlements bool
}

// UserColumns is the column list ScanUser expects, for callers that select
// users in their own queries (prefix it with an alias if needed).
const UserColumns = "id, email, name, password_hash, created_at, plan, role, approved_at, oidc_sub, " +
	"emoji, default_currency, pay_to, notify_expenses, notify_comments, notify_settlements"

// Scanner is *sql.Row or *sql.Rows.
type Scanner interface{ Scan(dest ...any) error }

// ScanUser reads one row selected with UserColumns.
func ScanUser(row Scanner) (*User, error) {
	var u User
	var approved sql.NullInt64
	var sub, emoji, payTo sql.NullString
	var nExp, nCom, nSet int64
	if err := row.Scan(&u.ID, &u.Email, &u.Name, &u.PasswordHash, &u.CreatedAt, &u.Plan, &u.Role,
		&approved, &sub, &emoji, &u.DefaultCurrency, &payTo, &nExp, &nCom, &nSet); err != nil {
		return nil, err
	}
	if approved.Valid {
		u.ApprovedAt = &approved.Int64
	}
	u.OIDCSub = nullString(sub)
	u.Emoji = nullString(emoji)
	u.PayTo = nullString(payTo)
	u.NotifyExpenses, u.NotifyComments, u.NotifySettlements = nExp != 0, nCom != 0, nSet != 0
	return &u, nil
}

func nullString(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	s := v.String
	return &s
}

// PublicUser is publicUser(): what the client may see about its own account.
type PublicUser struct {
	ID                string  `json:"id"`
	Email             string  `json:"email"`
	Name              string  `json:"name"`
	Plan              string  `json:"plan"`
	Emoji             *string `json:"emoji"`
	DefaultCurrency   string  `json:"defaultCurrency"`
	PayTo             *string `json:"payTo"`
	NotifyExpenses    bool    `json:"notifyExpenses"`
	NotifyComments    bool    `json:"notifyComments"`
	NotifySettlements bool    `json:"notifySettlements"`
}

// Public is publicUser(user).
func (u *User) Public() PublicUser {
	return PublicUser{
		ID: u.ID, Email: u.Email, Name: u.Name, Plan: u.Plan, Emoji: u.Emoji,
		DefaultCurrency: u.DefaultCurrency, PayTo: u.PayTo,
		NotifyExpenses: u.NotifyExpenses, NotifyComments: u.NotifyComments,
		NotifySettlements: u.NotifySettlements,
	}
}

// UserByID returns the account, or nil when there is none.
func (s *Service) UserByID(ctx context.Context, id string) (*User, error) {
	return s.userWhere(ctx, "id = ?", id)
}

// UserByEmail returns the account with that (already normalised) address.
func (s *Service) UserByEmail(ctx context.Context, email string) (*User, error) {
	return s.userWhere(ctx, "email = ?", email)
}

func (s *Service) userWhere(ctx context.Context, where string, args ...any) (*User, error) {
	u, err := ScanUser(s.db.QueryRowContext(ctx, "SELECT "+UserColumns+" FROM users WHERE "+where, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return u, err
}

// CountUsers is `count(*)` over users.
func (s *Service) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM users").Scan(&n)
	return n, err
}

// NormalizeEmail is normalizeEmail(): trimmed and lower-cased.
func NormalizeEmail(email string) string { return jsstr.Lower(jsstr.Trim(email)) }

// IsValidEmail is isValidEmail():
// /^[^\s@]+@[^\s@]+\.[^\s@]{2,}$/ and at most 254 UTF-16 units. Good enough to
// catch typos; real validation is whether the person can sign in.
//
// Spelled out rather than as a Go regexp because the JavaScript one counts
// UTF-16 units and uses JavaScript's \s.
func IsValidEmail(email string) bool {
	if jsstr.Len(email) > 254 {
		return false
	}
	for _, r := range email {
		if jsstr.IsSpace(r) {
			return false
		}
	}
	at := strings.IndexByte(email, '@')
	if at <= 0 || strings.Count(email, "@") != 1 {
		return false
	}
	domain := email[at+1:]
	// [^\s@]+ \. [^\s@]{2,}: some dot with at least one unit before it and
	// at least two after it.
	units := jsstr.Units(domain)
	for i := 1; i < len(units)-2; i++ {
		if units[i] == '.' {
			return true
		}
	}
	return false
}

// PasswordProblem is passwordProblem(): a length floor and ceiling, in UTF-16
// units, and nothing about composition.
func PasswordProblem(password string) apierr.Code {
	n := jsstr.Len(password)
	if n < 8 {
		return apierr.PasswordShort
	}
	if n > 200 {
		return apierr.PasswordLong
	}
	return ""
}

// CreateUser is createUser(). It returns nil (and no error) when the address
// is already registered: the unique index on email is what makes concurrent
// registrations safe. The first account ever is the admin and is approved;
// approved lets invitations and the open mode skip the queue.
func (s *Service) CreateUser(ctx context.Context, email, name, password string, approved bool) (*User, error) {
	id := db.NewID()
	now := s.nowMS()

	count, err := s.CountUsers(ctx)
	if err != nil {
		return nil, err
	}
	isFirst := count == 0

	hash, err := s.HashPassword(ctx, password)
	if err != nil {
		return nil, err
	}
	u := &User{
		ID:                id,
		Email:             NormalizeEmail(email),
		Name:              jsstr.Slice(jsstr.Trim(name), 80),
		PasswordHash:      hash,
		CreatedAt:         now,
		Plan:              "free",
		Role:              "user",
		DefaultCurrency:   "EUR",
		NotifyExpenses:    true,
		NotifyComments:    true,
		NotifySettlements: true,
	}
	if isFirst {
		u.Role = "admin"
	}
	if isFirst || approved {
		u.ApprovedAt = &now
	}

	if _, err := s.db.ExecContext(ctx, `INSERT INTO users
		(id, email, name, password_hash, created_at, plan, role, approved_at, oidc_sub,
		 emoji, default_currency, pay_to, notify_expenses, notify_comments, notify_settlements)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, NULL, NULL, ?, NULL, 1, 1, 1)`,
		u.ID, u.Email, u.Name, u.PasswordHash, u.CreatedAt, u.Plan, u.Role, u.ApprovedAt, u.DefaultCurrency); err != nil {
		// Node returns null on any insert failure; a constraint violation is the
		// expected one (email taken).
		return nil, nil
	}

	// On a fresh install the first account adopts any trip left without an
	// owner, which is how a database restored from before accounts existed
	// stays reachable.
	if isFirst {
		if _, err := s.db.ExecContext(ctx, "UPDATE trips SET owner_id = ? WHERE owner_id IS NULL", id); err != nil {
			return nil, err
		}
	}
	return u, nil
}

// Authenticate is authenticate(): the account when the password matches, nil
// otherwise. An unknown address still costs a hash, so timing does not tell
// which addresses exist. A match on an older cost is rehashed.
func (s *Service) Authenticate(ctx context.Context, email, password string) (*User, error) {
	u, err := s.UserByEmail(ctx, NormalizeEmail(email))
	if err != nil {
		return nil, err
	}
	if u == nil {
		if _, err := s.HashPassword(ctx, password); err != nil {
			return nil, err
		}
		return nil, nil
	}
	if !s.VerifyPassword(ctx, password, u.PasswordHash) {
		return nil, nil
	}
	if !strings.HasPrefix(u.PasswordHash, currentPrefix) {
		hash, err := s.HashPassword(ctx, password)
		if err != nil {
			return nil, err
		}
		if _, err := s.db.ExecContext(ctx, "UPDATE users SET password_hash = ? WHERE id = ?", hash, u.ID); err != nil {
			return nil, err
		}
	}
	return u, nil
}

// ProfileUpdate is the PATCH /api/auth/me body, field by field. A field that
// is absent from the JSON is not touched; one that is present (even as null)
// is validated. Each value is the raw JSON-decoded value (string, float64,
// bool, nil, map, slice).
type ProfileUpdate map[string]any

// UpdateProfile is updateProfile(). It returns the updated account, or the
// refusal code.
func (s *Service) UpdateProfile(ctx context.Context, userID string, in ProfileUpdate) (*User, apierr.Code, error) {
	sets := []string{}
	args := []any{}
	set := func(col string, v any) {
		sets = append(sets, col+" = ?")
		args = append(args, v)
	}

	if v, ok := in["name"]; ok {
		name := ""
		if str, isStr := v.(string); isStr {
			name = jsstr.Trim(str)
		}
		if n := jsstr.Len(name); n < 1 || n > 80 {
			return nil, apierr.NameLength, nil
		}
		set("name", name)
	}

	if v, ok := in["emoji"]; ok {
		// Null is a valid answer: "whichever is next", the positional default.
		if str, isStr := v.(string); v == nil || (isStr && str == "") {
			set("emoji", nil)
		} else if isStr && model.IsEmoji(str) {
			set("emoji", str)
		} else {
			return nil, apierr.InvalidEmoji, nil
		}
	}

	if v, ok := in["defaultCurrency"]; ok {
		code, _ := v.(string)
		if !model.IsCurrency(code) {
			return nil, apierr.InvalidCurrency, nil
		}
		set("default_currency", code)
	}

	if v, ok := in["payTo"]; ok {
		payTo := ""
		if str, isStr := v.(string); isStr {
			payTo = jsstr.Trim(str)
		}
		if jsstr.Len(payTo) > 140 {
			return nil, apierr.PayToLong, nil
		}
		// Empty means "I publish nothing", which has to be undoable.
		if payTo == "" {
			set("pay_to", nil)
		} else {
			set("pay_to", payTo)
		}
	}

	for _, f := range []struct{ key, col string }{
		{"notifyExpenses", "notify_expenses"},
		{"notifyComments", "notify_comments"},
		{"notifySettlements", "notify_settlements"},
	} {
		if v, ok := in[f.key]; ok {
			set(f.col, db.Bool(truthy(v)))
		}
	}

	if len(sets) > 0 {
		args = append(args, userID)
		if _, err := s.db.ExecContext(ctx, "UPDATE users SET "+strings.Join(sets, ", ")+" WHERE id = ?", args...); err != nil {
			return nil, "", err
		}
	}

	u, err := s.UserByID(ctx, userID)
	if err != nil {
		return nil, "", err
	}
	if u == nil {
		return nil, apierr.NotFound, nil
	}
	return u, "", nil
}

// truthy is JavaScript's Boolean(v) for a JSON-decoded value.
func truthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case float64:
		return t != 0 && t == t // NaN is falsy
	case string:
		return t != ""
	default:
		return true // objects and arrays
	}
}
