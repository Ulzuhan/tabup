package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/Ulzuhan/tabup/internal/balances"
	"github.com/Ulzuhan/tabup/internal/db"
	"github.com/Ulzuhan/tabup/internal/jsstr"
	"github.com/Ulzuhan/tabup/internal/model"
)

// MemberForUser is memberForUser(): which participant an account is in a
// trip, or nil.
func MemberForUser(ctx context.Context, q db.Querier, tripID, userID string) (*Seat, error) {
	var s Seat
	var uid sql.NullString
	err := q.QueryRowContext(ctx, `SELECT "id", "name", "emoji", "user_id" FROM "members"
		WHERE ("members"."trip_id" = ? AND "members"."user_id" = ?)`, tripID, userID).
		Scan(&s.ID, &s.Name, &s.Emoji, &uid)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.UserID = strPtr(uid)
	return &s, nil
}

// GrantAccess is grantAccess(): lets an account into a trip. Idempotent;
// false when the insert failed (Node swallowed the error the same way).
func GrantAccess(ctx context.Context, q db.Querier, tripID, userID string) bool {
	_, err := q.ExecContext(ctx, `INSERT INTO "trip_access" ("trip_id", "user_id", "created_at")
		VALUES (?, ?, ?) ON CONFLICT ("trip_id", "user_id") DO NOTHING`, tripID, userID, db.NowMS())
	return err == nil
}

// stillInTrip is stillInTrip(): the owner, or anyone with a grant.
func stillInTrip(ctx context.Context, q db.Querier, tripID, userID string) (bool, error) {
	var owner sql.NullString
	err := q.QueryRowContext(ctx, `SELECT "owner_id" FROM "trips" WHERE "trips"."id" = ?`, tripID).Scan(&owner)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if err == nil && owner.Valid && owner.String == userID {
		return true, nil
	}
	return hasGrant(ctx, q, tripID, userID)
}

func hasGrant(ctx context.Context, q db.Querier, tripID, userID string) (bool, error) {
	var one string
	err := q.QueryRowContext(ctx, `SELECT "user_id" FROM "trip_access"
		WHERE ("trip_access"."trip_id" = ? AND "trip_access"."user_id" = ?)`, tripID, userID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func memberCount(ctx context.Context, q db.Querier, tripID string) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM "members" WHERE "members"."trip_id" = ?`, tripID).Scan(&n)
	return n, err
}

// AddMember is addMember(): a new participant at the end of the list. userID
// "" makes a free name (and leaves userId out of the answer).
func AddMember(ctx context.Context, q db.Querier, tripID, name, emoji, userID string) (*Seat, error) {
	if !IsValidID(tripID) {
		return nil, nil
	}
	id := GenerateID()
	count, err := memberCount(ctx, q, tripID)
	if err != nil {
		return nil, err
	}
	if _, err := q.ExecContext(ctx, `INSERT INTO "members"
		("id", "trip_id", "name", "emoji", "position", "user_id") VALUES (?, ?, ?, ?, ?, ?)`,
		id, tripID, name, emoji, count, nullIfEmpty(userID)); err != nil {
		return nil, err
	}
	if err := touchTrip(ctx, q, tripID); err != nil {
		return nil, err
	}
	seat := &Seat{ID: id, Name: name, Emoji: emoji}
	if userID != "" {
		uid := userID
		seat.UserID = &uid
	}
	return seat, nil
}

// emojiForSeat is emojiParaAsiento(): the face the account chose, unless
// somebody in this trip already wears it; otherwise the one for the position.
func emojiForSeat(ctx context.Context, q db.Querier, tripID, userID string, position int) (string, error) {
	var chosen sql.NullString
	err := q.QueryRowContext(ctx, `SELECT "emoji" FROM "users" WHERE "users"."id" = ?`, userID).Scan(&chosen)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if chosen.Valid && chosen.String != "" {
		var id string
		err := q.QueryRowContext(ctx, `SELECT "id" FROM "members"
			WHERE ("members"."trip_id" = ? AND "members"."emoji" = ?)`, tripID, chosen.String).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return chosen.String, nil
		}
		if err != nil {
			return "", err
		}
	}
	return model.Emojis[position%len(model.Emojis)], nil
}

// SeatUser is seatUser(): the account's own place in a trip, under its name
// (numbered if taken). Idempotent.
func SeatUser(ctx context.Context, q db.Querier, tripID, userID, userName string) (*Seat, error) {
	if !IsValidID(tripID) {
		return nil, nil
	}
	if existing, err := MemberForUser(ctx, q, tripID, userID); err != nil || existing != nil {
		return existing, err
	}
	count, err := memberCount(ctx, q, tripID)
	if err != nil {
		return nil, err
	}
	base := jsstr.Slice(jsstr.Trim(userName), 50)
	if base == "" {
		base = "?"
	}
	name := base
	for n := 2; ; n++ {
		taken, err := MemberNameTaken(ctx, q, tripID, name, "")
		if err != nil {
			return nil, err
		}
		if !taken {
			break
		}
		name = jsstr.Slice(base, 46) + " " + strconv.Itoa(n)
	}
	emoji, err := emojiForSeat(ctx, q, tripID, userID, count)
	if err != nil {
		return nil, err
	}
	return AddMember(ctx, q, tripID, name, emoji, userID)
}

// reservedMembers is reservedMembers(): seats a live invitation is
// holding for one particular person.
func reservedMembers(ctx context.Context, q db.Querier, tripID string) (map[string]bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT "member_id" FROM "invites"
		WHERE ("invites"."trip_id" = ? AND "invites"."expires_at" > ?)`, tripID, db.NowMS())
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for rows.Next() {
		var id sql.NullString
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		if id.Valid && id.String != "" {
			out[id.String] = true
		}
	}
	return out, closeRows(rows)
}

// UnlinkedMembers is unlinkedMembers(): free names nobody has claimed or
// reserved, and that never belonged to an account now gone.
func UnlinkedMembers(ctx context.Context, q db.Querier, tripID string) ([]FreeMember, error) {
	reserved, err := reservedMembers(ctx, q, tripID)
	if err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, `SELECT "id", "name", "emoji" FROM "members"
		WHERE ("members"."trip_id" = ? AND "members"."user_id" IS NULL AND "members"."former_account" = ?)
		ORDER BY "members"."position" ASC`, tripID, 0)
	if err != nil {
		return nil, err
	}
	out := []FreeMember{}
	for rows.Next() {
		var m FreeMember
		if err := rows.Scan(&m.ID, &m.Name, &m.Emoji); err != nil {
			rows.Close()
			return nil, err
		}
		if !reserved[m.ID] {
			out = append(out, m)
		}
	}
	return out, closeRows(rows)
}

// ClaimMember is claimMember(): ties a free participant to an account. Nil
// if the account already has a seat here, the seat is reserved for somebody
// else (unless allowReserved), or it is not free any more.
func ClaimMember(ctx context.Context, q db.Querier, tripID, memberID, userID string, allowReserved bool) (*Seat, error) {
	if !IsValidID(tripID) || !IsValidID(memberID) {
		return nil, nil
	}
	if seat, err := MemberForUser(ctx, q, tripID, userID); err != nil || seat != nil {
		return nil, err
	}
	if !allowReserved {
		reserved, err := reservedMembers(ctx, q, tripID)
		if err != nil {
			return nil, err
		}
		if reserved[memberID] {
			return nil, nil
		}
	}
	res, err := q.ExecContext(ctx, `UPDATE "members" SET "user_id" = ?
		WHERE ("members"."id" = ? AND "members"."trip_id" = ? AND "members"."user_id" IS NULL AND "members"."former_account" = 0)`,
		userID, memberID, tripID)
	if err != nil {
		return nil, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return nil, err
	}
	if err := touchTrip(ctx, q, tripID); err != nil {
		return nil, err
	}
	return MemberForUser(ctx, q, tripID, userID)
}

// RenameMember is renameMember(): the alias, trimmed and cut to 50.
func RenameMember(ctx context.Context, q db.Querier, tripID, memberID, name string) (bool, error) {
	if !IsValidID(tripID) || !IsValidID(memberID) {
		return false, nil
	}
	trimmed := jsstr.Slice(jsstr.Trim(name), 50)
	if trimmed == "" {
		return false, nil
	}
	res, err := q.ExecContext(ctx, `UPDATE "members" SET "name" = ?
		WHERE ("members"."id" = ? AND "members"."trip_id" = ?)`, trimmed, memberID, tripID)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	return true, touchTrip(ctx, q, tripID)
}

// MemberNameTaken is memberNameTaken(): whether another participant (not
// exceptID) already goes by that name, ignoring case and surrounding space.
func MemberNameTaken(ctx context.Context, q db.Querier, tripID, name, exceptID string) (bool, error) {
	wanted := jsstr.Lower(jsstr.Trim(name))
	rows, err := q.QueryContext(ctx, `SELECT "id", "name" FROM "members" WHERE "members"."trip_id" = ?`, tripID)
	if err != nil {
		return false, err
	}
	taken := false
	for rows.Next() {
		var id, n string
		if err := rows.Scan(&id, &n); err != nil {
			rows.Close()
			return false, err
		}
		if id != exceptID && jsstr.Lower(jsstr.Trim(n)) == wanted {
			taken = true
		}
	}
	return taken, closeRows(rows)
}

// RemovalRefusal is RemovalRefusal: why nothing was removed.
type RemovalRefusal struct {
	Reason string // "owner" | "balance"
	Names  []string
}

// RemovalResult is what removeMembers() returns.
type RemovalResult struct {
	Removed  int
	Released int
	Refused  *RemovalRefusal
}

// RemoveMembers is removeMembers(): somebody still in the trip loses their
// access and keeps their seat; anything else is deleted with its figures.
// The owner's own seat, and deleting anybody the money still says something
// about, are refused before anything is written.
func RemoveMembers(ctx context.Context, sqlDB *sql.DB, tripID string, memberIDs []string) (RemovalResult, error) {
	var empty RemovalResult
	if !IsValidID(tripID) || len(memberIDs) == 0 {
		return empty, nil
	}
	var owner sql.NullString
	err := sqlDB.QueryRowContext(ctx, `SELECT "owner_id" FROM "trips" WHERE "trips"."id" = ?`, tripID).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return empty, nil
	}
	if err != nil {
		return empty, err
	}

	type row struct {
		id     string
		userID sql.NullString
		name   string
	}
	var rows []row
	for _, memberID := range memberIDs {
		if !IsValidID(memberID) {
			continue
		}
		var r row
		err := sqlDB.QueryRowContext(ctx, `SELECT "id", "user_id", "name" FROM "members"
			WHERE ("members"."id" = ? AND "members"."trip_id" = ?)`, memberID, tripID).Scan(&r.id, &r.userID, &r.name)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return empty, err
		}
		rows = append(rows, r)
	}

	for _, r := range rows {
		if r.userID.Valid && r.userID.String != "" && owner.Valid && r.userID.String == owner.String {
			return RemovalResult{Refused: &RemovalRefusal{Reason: "owner", Names: []string{r.name}}}, nil
		}
	}

	stillIn := func(q db.Querier, userID sql.NullString) (bool, error) {
		if !userID.Valid || userID.String == "" {
			return false, nil
		}
		return hasGrant(ctx, q, tripID, userID.String)
	}

	// Nobody is deleted while the money still says something about them.
	var doomed []row
	for _, r := range rows {
		in, err := stillIn(sqlDB, r.userID)
		if err != nil {
			return empty, err
		}
		if !in {
			doomed = append(doomed, r)
		}
	}
	if len(doomed) > 0 {
		trip, err := GetTrip(ctx, sqlDB, tripID)
		if err != nil {
			return empty, err
		}
		var list []balances.Balance
		if trip != nil {
			list = balances.CalculateBalances(trip.Maths())
		}
		var owing []string
		for _, r := range doomed {
			balance := 0.0
			for _, b := range list {
				if b.MemberID == r.id {
					balance = b.Balance
					break
				}
			}
			if balances.ToCents(balance) != 0 {
				owing = append(owing, r.name)
			}
		}
		if len(owing) > 0 {
			return RemovalResult{Refused: &RemovalRefusal{Reason: "balance", Names: owing}}, nil
		}
	}

	var result RemovalResult
	err = db.InTx(ctx, sqlDB, func(tx *sql.Tx) error {
		for _, r := range rows {
			in, err := stillIn(tx, r.userID)
			if err != nil {
				return err
			}
			if in {
				if _, err := tx.ExecContext(ctx, `DELETE FROM "trip_access"
					WHERE ("trip_access"."trip_id" = ? AND "trip_access"."user_id" = ?)`,
					tripID, r.userID.String); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, `DELETE FROM app_settings WHERE key = ?`, readerPrefix(r.userID.String)+tripID); err != nil {
					return err
				}
				result.Released++
				continue
			}
			// Clear reservations before the foreign key can turn them into open links.
			if _, err := tx.ExecContext(ctx, `DELETE FROM invites WHERE trip_id = ? AND member_id = ?`, tripID, r.id); err != nil {
				return err
			}
			res, err := tx.ExecContext(ctx, `DELETE FROM "members"
				WHERE ("members"."id" = ? AND "members"."trip_id" = ?)`, r.id, tripID)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			result.Removed += int(n)
		}
		if result.Removed > 0 || result.Released > 0 {
			return touchTrip(ctx, tx, tripID)
		}
		return nil
	})
	if err != nil {
		return RemovalResult{}, err
	}
	return result, nil
}

// TransferResult is the answer of TransferOwnership.
type TransferResult string

const (
	TransferOK           TransferResult = "ok"
	TransferMissing      TransferResult = "missing"
	TransferNotAnAccount TransferResult = "not-an-account"
)

// TransferOwnership is transferOwnership(): hands a trip to an account still
// in it; the old owner stays in as an ordinary member.
func TransferOwnership(ctx context.Context, sqlDB *sql.DB, tripID, memberID string) (TransferResult, error) {
	if !IsValidID(tripID) || !IsValidID(memberID) {
		return TransferMissing, nil
	}
	var previous sql.NullString
	err := sqlDB.QueryRowContext(ctx, `SELECT "owner_id" FROM "trips" WHERE "trips"."id" = ?`, tripID).Scan(&previous)
	if errors.Is(err, sql.ErrNoRows) {
		return TransferMissing, nil
	}
	if err != nil {
		return "", err
	}
	var target sql.NullString
	err = sqlDB.QueryRowContext(ctx, `SELECT "user_id" FROM "members"
		WHERE ("members"."id" = ? AND "members"."trip_id" = ?)`, memberID, tripID).Scan(&target)
	if errors.Is(err, sql.ErrNoRows) {
		return TransferMissing, nil
	}
	if err != nil {
		return "", err
	}
	if !target.Valid || target.String == "" {
		return TransferNotAnAccount, nil
	}
	in, err := stillInTrip(ctx, sqlDB, tripID, target.String)
	if err != nil {
		return "", err
	}
	if !in {
		return TransferNotAnAccount, nil
	}

	err = db.InTx(ctx, sqlDB, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE "trips" SET "owner_id" = ? WHERE "trips"."id" = ?`,
			target.String, tripID); err != nil {
			return err
		}
		// The outgoing owner held no grant: owning the trip was their way in.
		if previous.Valid && previous.String != "" {
			if _, err := tx.ExecContext(ctx, `INSERT INTO "trip_access" ("trip_id", "user_id", "created_at")
				VALUES (?, ?, ?) ON CONFLICT ("trip_id", "user_id") DO NOTHING`,
				tripID, previous.String, db.NowMS()); err != nil {
				return err
			}
		}
		return touchTrip(ctx, tx, tripID)
	})
	if err != nil {
		return "", err
	}
	return TransferOK, nil
}
