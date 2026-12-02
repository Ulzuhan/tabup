package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/Ulzuhan/tabup/internal/db"
	"github.com/Ulzuhan/tabup/internal/jsstr"
)

// Identity is what the provider says about the person signing in
// (OidcIdentity in src/lib/oidc.ts).
type Identity struct {
	Sub   string
	Email string
	// Name is nil when the provider sent none.
	Name          *string
	EmailVerified bool
}

// ErrUnverifiedEmailTaken is linkOrCreateFromIdentity refusing to hand a local
// account to an identity whose address the provider has not verified.
type ErrUnverifiedEmailTaken struct{ Email string }

func (e ErrUnverifiedEmailTaken) Error() string {
	// The Node message, so the error log reads the same from either server.
	return fmt.Sprintf("correo sin verificar y ya existe una cuenta con él: enlace no automático (%s)", e.Email)
}

// LinkOrCreateFromIdentity is linkOrCreateFromIdentity(): the account behind
// a provider identity, matched by sub, then (only with a verified address) by
// email, else created and approved on the spot. Provider accounts get an
// unusable `oidc$<random>` password hash.
func (s *Service) LinkOrCreateFromIdentity(ctx context.Context, id Identity) (*User, error) {
	email := NormalizeEmail(id.Email)
	now := s.nowMS()

	linked, err := s.userWhere(ctx, "oidc_sub = ?", id.Sub)
	if err != nil {
		return nil, err
	}
	if linked != nil {
		if _, err := s.db.ExecContext(ctx, "UPDATE users SET email = ? WHERE id = ?", email, linked.ID); err != nil {
			return nil, err
		}
		linked.Email = email
		return linked, nil
	}

	byEmail, err := s.UserByEmail(ctx, email)
	if err != nil {
		return nil, err
	}
	if byEmail != nil && !id.EmailVerified {
		return nil, ErrUnverifiedEmailTaken{Email: email}
	}
	if byEmail != nil {
		approved := now
		if byEmail.ApprovedAt != nil {
			approved = *byEmail.ApprovedAt
		}
		if _, err := s.db.ExecContext(ctx, "UPDATE users SET oidc_sub = ?, approved_at = ? WHERE id = ?",
			id.Sub, approved, byEmail.ID); err != nil {
			return nil, err
		}
		sub := id.Sub
		byEmail.OIDCSub = &sub
		byEmail.ApprovedAt = &approved
		return byEmail, nil
	}

	count, err := s.CountUsers(ctx)
	if err != nil {
		return nil, err
	}
	name := strings.SplitN(email, "@", 2)[0]
	if id.Name != nil {
		name = *id.Name
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil, err
	}
	sub := id.Sub
	u := &User{
		ID:                db.NewID(),
		Email:             email,
		Name:              jsstr.Slice(jsstr.Trim(name), 80),
		PasswordHash:      "oidc$" + hex.EncodeToString(random[:]),
		CreatedAt:         now,
		Plan:              "free",
		Role:              "user",
		ApprovedAt:        &now,
		DefaultCurrency:   "EUR",
		NotifyExpenses:    true,
		NotifyComments:    true,
		NotifySettlements: true,
		OIDCSub:           &sub,
	}
	if count == 0 {
		u.Role = "admin"
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO users
		(id, email, name, password_hash, created_at, plan, role, approved_at, oidc_sub,
		 emoji, default_currency, pay_to, notify_expenses, notify_comments, notify_settlements)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, 'EUR', NULL, 1, 1, 1)`,
		u.ID, u.Email, u.Name, u.PasswordHash, u.CreatedAt, u.Plan, u.Role, now, sub); err != nil {
		return nil, err
	}
	return u, nil
}
