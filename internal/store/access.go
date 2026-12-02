// Package store is the data-access layer for trips and everything in them
// (src/lib/store.ts).
//
// This file is the part the HTTP core needs before the rest exists: who may
// see a trip, how ids are checked, how many trips an account owns, and who is
// in a trip for notifications. It belongs to the core; the rest of the
// package belongs to the trips work.
package store

import (
	"context"
	"database/sql"
	"errors"
	"regexp"

	"github.com/Ulzuhan/tabup/internal/db"
)

// idRE: ids come from the URL, so they are checked before reaching a query.
var idRE = regexp.MustCompile(`^[0-9a-f]{8,32}$`)

// IsValidID is isValidId().
func IsValidID(id string) bool { return idRE.MatchString(id) }

// GenerateID is generateId(): 32 hex characters.
func GenerateID() string { return db.NewID() }

// Access is what a visitor may do with a trip: "none", "member" or "owner".
type Access string

const (
	AccessNone   Access = "none"
	AccessMember Access = "member"
	AccessOwner  Access = "owner"
)

// AccessLevel is accessLevel(): the owner keeps the trip itself; everybody
// with a grant in trip_access is a member; anybody else sees nothing. There
// is no anonymous access: a trip link is not a credential.
func AccessLevel(ctx context.Context, q db.Querier, tripID, userID string) (Access, error) {
	if userID == "" {
		return AccessNone, nil
	}
	var owner sql.NullString
	err := q.QueryRowContext(ctx, "SELECT owner_id FROM trips WHERE id = ?", tripID).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return AccessNone, nil
	}
	if err != nil {
		return AccessNone, err
	}
	if owner.Valid && owner.String == userID {
		return AccessOwner, nil
	}
	var one int
	err = q.QueryRowContext(ctx, "SELECT 1 FROM trip_access WHERE trip_id = ? AND user_id = ?", tripID, userID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return AccessNone, nil
	}
	if err != nil {
		return AccessNone, err
	}
	return AccessMember, nil
}

// CanRead is canRead().
func CanRead(level Access) bool { return level != AccessNone }

// CanWrite is canWrite(): the same answer as reading, on purpose — everybody
// in a trip is one of the people its bills are split between. Changing an
// existing row is a per-row question (authorRule), not this one.
func CanWrite(level Access) bool { return level != AccessNone }

// OwnedTripCount is ownedTripCount(): how many trips an account owns.
func OwnedTripCount(ctx context.Context, q db.Querier, userID string) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, "SELECT COUNT(*) FROM trips WHERE owner_id = ?", userID).Scan(&n)
	return n, err
}

// OthersInTrip is othersInTrip() of src/lib/push.ts: everyone in a trip (the
// owner and every grant) except whoever just acted (actorID, may be "").
func OthersInTrip(ctx context.Context, q db.Querier, tripID, actorID string) ([]string, error) {
	var owner sql.NullString
	err := q.QueryRowContext(ctx, "SELECT owner_id FROM trips WHERE id = ?", tripID).Scan(&owner)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	query, args := "SELECT user_id FROM trip_access WHERE trip_id = ?", []any{tripID}
	if actorID != "" {
		query, args = "SELECT user_id FROM trip_access WHERE trip_id = ? AND user_id <> ?", []any{tripID, actorID}
	}
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if owner.Valid && owner.String != "" && owner.String != actorID && !seen[owner.String] {
		out = append(out, owner.String)
	}
	return out, nil
}
