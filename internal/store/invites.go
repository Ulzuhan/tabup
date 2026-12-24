package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"strings"

	"github.com/Ulzuhan/tabup/internal/db"
	"github.com/Ulzuhan/tabup/internal/jsstr"
)

// inviteDays: long enough for a trip to be planned, short enough to stop
// mattering.
const inviteDays = 7
const personalPrefix = "p_"

// Invite is what createInvite() returns: {token, expiresAt}.
type Invite struct {
	Token     string `json:"token"`
	ExpiresAt int64  `json:"expiresAt"`
}

// newInviteToken is randomBytes(24).toString("base64url").
func newInviteToken() string {
	var b [24]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("crypto/rand: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// CreateInvite is createInvite(): an invitation link, optionally made for one
// member and address. One live invitation per address per trip: a new one
// replaces the old.
func CreateInvite(ctx context.Context, q db.Querier, tripID, memberID, email string) (*Invite, error) {
	if !IsValidID(tripID) {
		return nil, nil
	}
	token := newInviteToken()
	// A deleted participant (ON DELETE SET NULL) must never turn a
	// personal invitation into a reusable group link.
	if memberID != "" && email == "" {
		token = personalPrefix + token
	}
	now := db.NowMS()
	expiresAt := now + inviteDays*24*60*60*1000
	if email != "" {
		if _, err := q.ExecContext(ctx, `DELETE FROM "invites"
			WHERE ("invites"."trip_id" = ? AND "invites"."email" = ?)`, tripID, email); err != nil {
			return nil, err
		}
	}
	if _, err := q.ExecContext(ctx, `INSERT INTO "invites"
		("token", "trip_id", "created_at", "expires_at", "member_id", "email") VALUES (?, ?, ?, ?, ?, ?)`,
		token, tripID, now, expiresAt, nullIfEmpty(memberID), nullIfEmpty(email)); err != nil {
		return nil, err
	}
	return &Invite{Token: token, ExpiresAt: expiresAt}, nil
}

// PendingInvite is pendingInviteFor()'s answer.
type PendingInvite struct {
	Token     string
	ExpiresAt int64
	MemberID  string
}

// PendingInviteFor is pendingInviteFor(): a live invitation already waiting
// for an address, whose seat nobody has taken yet.
func PendingInviteFor(ctx context.Context, q db.Querier, tripID, email string) (*PendingInvite, error) {
	var p PendingInvite
	var memberID sql.NullString
	err := q.QueryRowContext(ctx, `SELECT "invites"."token", "invites"."expires_at", "invites"."member_id"
		FROM "invites" INNER JOIN "members" ON "members"."id" = "invites"."member_id"
		WHERE ("invites"."trip_id" = ? AND "invites"."email" = ? AND "invites"."expires_at" > ?
			AND "members"."user_id" IS NULL)`, tripID, email, db.NowMS()).Scan(&p.Token, &p.ExpiresAt, &memberID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !memberID.Valid || memberID.String == "" {
		return nil, nil
	}
	p.MemberID = memberID.String
	return &p, nil
}

// InviteDetails is InviteDetails of src/lib/store.ts.
type InviteDetails struct {
	TripID     string
	TripName   string
	MemberID   *string
	MemberName *string
	ExpiresAt  int64
	Email      string
}

// ReadInvite is readInvite(): nil for an unknown, expired or over-long
// token, or one whose trip is gone. The seat it names is reported only while
// it is still free.
func ReadInvite(ctx context.Context, q db.Querier, token string) (*InviteDetails, error) {
	if token == "" || jsstr.Len(token) > 64 {
		return nil, nil
	}
	var tripID string
	var expiresAt int64
	var memberID, email sql.NullString
	err := q.QueryRowContext(ctx, `SELECT "trip_id", "expires_at", "member_id", "email" FROM "invites"
		WHERE "invites"."token" = ?`, token).Scan(&tripID, &expiresAt, &memberID, &email)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if expiresAt <= db.NowMS() || (!memberID.Valid && (email.Valid || isPersonalToken(token))) {
		return nil, nil
	}
	var tripName string
	err = q.QueryRowContext(ctx, `SELECT "name" FROM "trips" WHERE "trips"."id" = ?`, tripID).Scan(&tripName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	details := &InviteDetails{TripID: tripID, TripName: tripName, ExpiresAt: expiresAt, Email: email.String}
	if memberID.Valid && memberID.String != "" {
		var id, name string
		err := q.QueryRowContext(ctx, `SELECT "id", "name" FROM "members"
			WHERE id = ? AND trip_id = ? AND user_id IS NULL AND former_account = 0`, memberID.String, tripID).Scan(&id, &name)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		details.MemberID, details.MemberName = &id, &name
	}
	return details, nil
}

// Joiner is the account redeeming an invitation.
type Joiner struct {
	ID    string
	Name  string
	Email string
}

// Redeemed is what redeemInvite() returns: {tripId, memberId}.
type Redeemed struct {
	TripID   string  `json:"tripId"`
	MemberID *string `json:"memberId"`
}

// Legacy general invitations are 32 base64url characters and may start with p_.
func isPersonalToken(token string) bool {
	return len(token) == 32+len(personalPrefix) && strings.HasPrefix(token, personalPrefix)
}

var errUnavailable = errors.New("invitation unavailable")

// RedeemInvite leaves ordinary group links reusable. For a personal link,
// the grant, the existing seat and consumption of the token commit together.
// An unsuccessful claim must not leave even a read grant behind.
func RedeemInvite(ctx context.Context, sqlDB *sql.DB, token string, user Joiner) (*Redeemed, error) {
	var out *Redeemed
	err := db.InTx(ctx, sqlDB, func(tx *sql.Tx) error {
		var err error
		out, err = redeem(ctx, tx, token, user)
		if err == nil && out == nil {
			return errUnavailable
		}
		return err
	})
	if errors.Is(err, errUnavailable) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

func redeem(ctx context.Context, q db.Querier, token string, user Joiner) (*Redeemed, error) {
	invite, err := ReadInvite(ctx, q, token)
	if err != nil || invite == nil {
		return nil, err
	}

	// A pre-existing email reservation belongs to that address. New
	// name-only links are deliberately bearer links, like general links.
	if invite.Email != "" && !strings.EqualFold(invite.Email, jsstr.Trim(user.Email)) {
		return nil, nil
	}
	seatHere, err := MemberForUser(ctx, q, invite.TripID, user.ID)
	if err != nil {
		return nil, err
	}
	level, err := AccessLevel(ctx, q, invite.TripID, user.ID)
	if err != nil {
		return nil, err
	}
	if seatHere != nil && (level == AccessNone || invite.MemberID != nil) {
		return nil, nil
	}
	if level == AccessNone && !GrantAccess(ctx, q, invite.TripID, user.ID) {
		return nil, nil
	}

	seat := seatHere

	// A link made for one person seats them where they were expected, and a
	// label that is still the local part of their own address becomes their
	// account's name.
	if seat == nil && invite.MemberID != nil {
		if seat, err = ClaimMember(ctx, q, invite.TripID, *invite.MemberID, user.ID, true); err != nil {
			return nil, err
		}
		if seat == nil {
			return nil, nil
		}
		result, err := q.ExecContext(ctx, `DELETE FROM invites WHERE trip_id = ? AND member_id = ? AND token = ? AND expires_at > ?`, invite.TripID, seat.ID, token, db.NowMS())
		if err != nil {
			return nil, err
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return nil, err
		}
		fromAddress, _, _ := strings.Cut(user.Email, "@")
		if invite.Email != "" && seat.Name == fromAddress {
			taken, err := MemberNameTaken(ctx, q, invite.TripID, user.Name, "")
			if err != nil {
				return nil, err
			}
			if !taken {
				if _, err := RenameMember(ctx, q, invite.TripID, seat.ID, user.Name); err != nil {
					return nil, err
				}
				if seat, err = MemberForUser(ctx, q, invite.TripID, user.ID); err != nil {
					return nil, err
				}
			}
		}
	}

	// Nothing free that could be theirs: they join as themselves.
	if seat == nil {
		free, err := UnlinkedMembers(ctx, q, invite.TripID)
		if err != nil {
			return nil, err
		}
		if len(free) == 0 {
			if seat, err = SeatUser(ctx, q, invite.TripID, user.ID, user.Name); err != nil {
				return nil, err
			}
		}
	}

	out := &Redeemed{TripID: invite.TripID}
	if seat != nil {
		id := seat.ID
		out.MemberID = &id
	}
	return out, nil
}
