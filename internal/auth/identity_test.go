package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

// Linking by email: who may take over an account that already existed. The
// port of scripts/test-enlace-correo.mts, case for case.
//
// TabUp is the only one of the five tools that links a new provider identity
// to a local account by its email address. That is deliberate — it is how the
// accounts from before the provider migrate to it — and it is also the one
// place where somebody else's address could turn into their trips. It only
// happens when the provider says the address is verified.
//
//   - verified + existing account   → links: the migration keeps working
//   - unverified + existing account → does NOT link and does NOT create a
//     second one: it fails by name. Falling through to "create" would hit the
//     UNIQUE on email and the sign-in would die with an unexplained 500.
//   - already linked by sub         → the address does not matter, which is
//     what lets somebody change it at the provider without losing their trips
//   - nobody with that address      → created, verified or not: there is
//     nothing to take from anybody

func uniq() string {
	var b [3]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func accountsWith(t *testing.T, s *Service, email string) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM users WHERE email = ?", email).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestLinkVerifiedEmailKeepsTheExistingAccount(t *testing.T) {
	s := newService(t)
	ctx := context.Background()
	email := "heredera-" + uniq() + "@example.com"
	before, err := s.CreateUser(ctx, email, "Heredera", "contrasena-larga", true)
	if err != nil || before == nil {
		t.Fatalf("create: %v %v", before, err)
	}
	sub := "sub-" + uniq()
	after, err := s.LinkOrCreateFromIdentity(ctx, Identity{Sub: sub, Email: email, EmailVerified: true})
	if err != nil {
		t.Fatal(err)
	}
	if after.ID != before.ID {
		t.Fatalf("linked to %s, want the existing %s", after.ID, before.ID)
	}
	var stored *string
	if err := s.db.QueryRow("SELECT oidc_sub FROM users WHERE id = ?", before.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if after.OIDCSub == nil || *after.OIDCSub != sub || stored == nil || *stored != sub {
		t.Fatalf("sub not written: returned %v, stored %v", after.OIDCSub, stored)
	}
	if n := accountsWith(t, s, email); n != 1 {
		t.Fatalf("%d accounts with that address, want 1", n)
	}
}

func TestUnverifiedEmailDoesNotTakeAnExistingAccount(t *testing.T) {
	s := newService(t)
	ctx := context.Background()
	email := "ajena-" + uniq() + "@example.com"
	if u, err := s.CreateUser(ctx, email, "Ajena", "contrasena-larga", true); err != nil || u == nil {
		t.Fatalf("create: %v %v", u, err)
	}
	u, err := s.LinkOrCreateFromIdentity(ctx, Identity{Sub: "sub-" + uniq(), Email: email, EmailVerified: false})
	if u != nil {
		t.Fatalf("linked or created %+v", u)
	}
	var refused ErrUnverifiedEmailTaken
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "sin verificar") {
		t.Fatalf("want the named refusal, got %v", err)
	}
	if n := accountsWith(t, s, email); n != 1 {
		t.Fatalf("%d accounts with that address, want 1 (no second one)", n)
	}
	var sub *string
	if err := s.db.QueryRow("SELECT oidc_sub FROM users WHERE email = ?", email).Scan(&sub); err != nil {
		t.Fatal(err)
	}
	if sub != nil {
		t.Fatalf("the other person's account got sub %q", *sub)
	}
}

func TestLinkedBySubTheEmailDoesNotMatter(t *testing.T) {
	s := newService(t)
	ctx := context.Background()
	sub := "sub-" + uniq()
	first, err := s.LinkOrCreateFromIdentity(ctx, Identity{Sub: sub, Email: "antes-" + uniq() + "@example.com", EmailVerified: true})
	if err != nil {
		t.Fatal(err)
	}
	later, err := s.LinkOrCreateFromIdentity(ctx, Identity{Sub: sub, Email: "despues-" + uniq() + "@example.com", EmailVerified: false})
	if err != nil {
		t.Fatal(err)
	}
	if later.ID != first.ID {
		t.Fatalf("a new address made a new account: %s, want %s", later.ID, first.ID)
	}
}

func TestNobodyWithThatEmailIsCreatedVerifiedOrNot(t *testing.T) {
	s := newService(t)
	ctx := context.Background()
	for _, verified := range []bool{false, true} {
		email := "nadie-" + uniq() + "@example.com"
		created, err := s.LinkOrCreateFromIdentity(ctx, Identity{Sub: "sub-" + uniq(), Email: email, EmailVerified: verified})
		if err != nil {
			t.Fatalf("verified=%v: %v", verified, err)
		}
		if created == nil || created.ID == "" {
			t.Fatalf("verified=%v: no account", verified)
		}
		if n := accountsWith(t, s, email); n != 1 {
			t.Fatalf("verified=%v: %d accounts, want 1", verified, n)
		}
	}
}
