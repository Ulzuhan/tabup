package auth

import (
	"context"

	"github.com/Ulzuhan/tabup/internal/config"
)

// RegistrationMode is registrationMode(): closed (only invitations), approval
// (anyone may ask, the admin lets them in) or open.
func (s *Service) RegistrationMode() config.RegistrationMode { return s.opts.Registration }

// RegistrationOpen is registrationOpen(): whether the sign-up form is worth
// showing. The very first account is always allowed, or a fresh install could
// never be set up.
func (s *Service) RegistrationOpen(ctx context.Context) (bool, error) {
	n, err := s.CountUsers(ctx)
	if err != nil {
		return false, err
	}
	if n == 0 {
		return true, nil
	}
	return s.opts.Registration != config.RegistrationClosed, nil
}

// IsAdmin is isAdmin(): the instance's admin, and with an identity provider
// nobody is (accounts belong to the provider; there is nothing to approve).
func (s *Service) IsAdmin(u *User) bool {
	return u != nil && u.Role == "admin" && !s.opts.OIDCConfigured
}

// IsApproved is isApproved().
func IsApproved(u *User) bool { return u.ApprovedAt != nil }
