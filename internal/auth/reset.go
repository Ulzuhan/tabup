package auth

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Ulzuhan/tabup/internal/jsstr"
)

// Password-reset links (createPasswordReset, readPasswordReset,
// redeemPasswordReset). Ported here because they are account logic; the
// routes (/api/auth/reset, /reset/{token}) belong to the identity work.

// resetMinutes: long enough to open after lunch, short enough to be a dead
// string by the evening.
const resetMinutes = 60

// ResetState is "ok", "expired", "used" or "unknown".
type ResetState string

const (
	ResetOK      ResetState = "ok"
	ResetExpired ResetState = "expired"
	ResetUsed    ResetState = "used"
	ResetUnknown ResetState = "unknown"
)

// CreatePasswordReset issues a single-use link for one account, dropping any
// earlier one. It returns the token (shown once) and when it expires.
func (s *Service) CreatePasswordReset(ctx context.Context, userID string) (token string, expiresAt int64, err error) {
	token = NewToken()
	now := s.nowMS()
	expiresAt = now + resetMinutes*60*1000
	if _, err = s.db.ExecContext(ctx, "DELETE FROM password_resets WHERE user_id = ?", userID); err != nil {
		return "", 0, err
	}
	_, err = s.db.ExecContext(ctx,
		"INSERT INTO password_resets (token_hash, user_id, created_at, expires_at) VALUES (?, ?, ?, ?)",
		HashToken(token), userID, now, expiresAt)
	return token, expiresAt, err
}

// ResetInfo is what readPasswordReset() returns: the state and, when it is
// "ok", whose account it is.
type ResetInfo struct {
	State ResetState
	Email string
	Name  string
}

type resetRow struct {
	tokenHash string
	userID    string
	expiresAt int64
	usedAt    sql.NullInt64
}

func (s *Service) resetRow(ctx context.Context, token string) (*resetRow, error) {
	var r resetRow
	err := s.db.QueryRowContext(ctx,
		"SELECT token_hash, user_id, expires_at, used_at FROM password_resets WHERE token_hash = ?",
		HashToken(token)).Scan(&r.tokenHash, &r.userID, &r.expiresAt, &r.usedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &r, err
}

// ReadPasswordReset says what a link is worth, without spending it.
func (s *Service) ReadPasswordReset(ctx context.Context, token string) (ResetInfo, error) {
	if token == "" || jsstr.Len(token) > 64 {
		return ResetInfo{State: ResetUnknown}, nil
	}
	row, err := s.resetRow(ctx, token)
	if err != nil || row == nil {
		return ResetInfo{State: ResetUnknown}, err
	}
	// `if (row.usedAt)`: a zero used_at counts as unused, as in JavaScript.
	if row.usedAt.Valid && row.usedAt.Int64 != 0 {
		return ResetInfo{State: ResetUsed}, nil
	}
	if row.expiresAt < s.nowMS() {
		return ResetInfo{State: ResetExpired}, nil
	}
	u, err := s.UserByID(ctx, row.userID)
	if err != nil || u == nil {
		return ResetInfo{State: ResetUnknown}, err
	}
	return ResetInfo{State: ResetOK, Email: u.Email, Name: u.Name}, nil
}

// RedeemPasswordReset spends a link and sets the password; every other
// session of the account goes with it. The link is spent by the same UPDATE
// that checks it is unspent, so of two redemptions racing, exactly one wins
// and the other is told the link is used. On success the account is returned
// whole, so the caller can decide whether it may be signed in.
func (s *Service) RedeemPasswordReset(ctx context.Context, token, password string) (ResetState, *User, error) {
	row, err := s.resetRow(ctx, token)
	if err != nil {
		return "", nil, err
	}
	if row == nil {
		return ResetUnknown, nil, nil
	}
	if row.usedAt.Valid && row.usedAt.Int64 != 0 {
		return ResetUsed, nil, nil
	}
	if row.expiresAt < s.nowMS() {
		return ResetExpired, nil, nil
	}

	hash, err := s.HashPassword(ctx, password)
	if err != nil {
		return "", nil, err
	}

	claimed := false
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", nil, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx,
		"UPDATE password_resets SET used_at = ? WHERE token_hash = ? AND used_at IS NULL", s.nowMS(), row.tokenHash)
	if err != nil {
		return "", nil, err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		claimed = true
		if _, err := tx.ExecContext(ctx, "UPDATE users SET password_hash = ? WHERE id = ?", hash, row.userID); err != nil {
			return "", nil, err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ?", row.userID); err != nil {
			return "", nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return "", nil, err
	}
	if !claimed {
		return ResetUsed, nil, nil
	}

	u, err := s.UserByID(ctx, row.userID)
	if err != nil {
		return "", nil, err
	}
	if u == nil {
		return ResetUnknown, nil, nil
	}
	return ResetOK, u, nil
}
