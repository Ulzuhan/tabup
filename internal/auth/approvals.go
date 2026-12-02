package auth

import (
	"context"
)

// The admin's side of accounts (src/lib/auth.ts: pendingUsers, approveUser,
// rejectUser, approvedUsers, setPassword). Ported here so /api/admin/users
// and the admin page have them; the routes themselves belong to the identity
// work.

// PendingUser is a row of pendingUsers().
type PendingUser struct {
	ID        string `json:"id"`
	Email     string `json:"email"`
	Name      string `json:"name"`
	CreatedAt int64  `json:"createdAt"`
}

// ApprovedUser is a row of approvedUsers().
type ApprovedUser struct {
	ID        string `json:"id"`
	Email     string `json:"email"`
	Name      string `json:"name"`
	Role      string `json:"role"`
	CreatedAt int64  `json:"createdAt"`
}

// PendingUsers lists the accounts waiting on the admin, oldest first.
func (s *Service) PendingUsers(ctx context.Context) ([]PendingUser, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT id, email, name, created_at FROM users WHERE approved_at IS NULL ORDER BY created_at")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PendingUser{}
	for rows.Next() {
		var u PendingUser
		if err := rows.Scan(&u.ID, &u.Email, &u.Name, &u.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// ApprovedUsers lists every approved account, oldest first.
func (s *Service) ApprovedUsers(ctx context.Context) ([]ApprovedUser, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT id, email, name, role, created_at FROM users WHERE approved_at IS NOT NULL ORDER BY created_at")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ApprovedUser{}
	for rows.Next() {
		var u ApprovedUser
		if err := rows.Scan(&u.ID, &u.Email, &u.Name, &u.Role, &u.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// ApproveUser lets a waiting account in. False when there was nobody waiting
// with that id.
func (s *Service) ApproveUser(ctx context.Context, userID string) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		"UPDATE users SET approved_at = ? WHERE id = ? AND approved_at IS NULL", s.nowMS(), userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// RejectUser turns a request down by deleting the account; it only ever
// reaches an account that was never approved.
func (s *Service) RejectUser(ctx context.Context, userID string) (bool, error) {
	res, err := s.db.ExecContext(ctx, "DELETE FROM users WHERE id = ? AND approved_at IS NULL", userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// SetPassword sets somebody's password for them and signs them out
// everywhere. False when there is no such account.
func (s *Service) SetPassword(ctx context.Context, userID, password string) (bool, error) {
	hash, err := s.HashPassword(ctx, password)
	if err != nil {
		return false, err
	}
	res, err := s.db.ExecContext(ctx, "UPDATE users SET password_hash = ? WHERE id = ?", hash, userID)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}
	return true, s.DestroyAllSessions(ctx, userID)
}
