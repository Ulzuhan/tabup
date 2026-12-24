package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/Ulzuhan/tabup/internal/db"
)

// Revision reads only the visible group metadata. It avoids replaying the
// entire expense history on each refresh. Details also change when a comment
// is added or an invitation expires, without advancing the financial version.
// Call under the same trips read lock as the corresponding view.
func Revision(ctx context.Context, q db.Querier, account, id, scope string) (string, error) {
	hash := sha256.New()
	enc := json.NewEncoder(hash)
	if err := enc.Encode([]string{"sync1", account, id, scope}); err != nil {
		return "", err
	}
	if id != "" {
		var version int64
		var pref string
		var invites int
		err := q.QueryRowContext(ctx, `SELECT t.version, coalesce(p.value,''),
            CASE WHEN t.owner_id=?1 THEN (SELECT count(*) FROM invites WHERE trip_id=t.id AND expires_at>?4) ELSE 0 END
            FROM trips t LEFT JOIN app_settings p ON p.key=?2 || t.id WHERE t.id=?3`,
			account, readerPrefix(account), id, db.NowMS()).Scan(&version, &pref, &invites)
		if err != nil {
			return "", err
		}
		if err := enc.Encode([]any{version, pref, invites}); err != nil {
			return "", err
		}
		// Returning to a retained seat can change inTrip without changing
		// the financial version. Include only fields visible to this reader.
		members, err := q.QueryContext(ctx, `SELECT m.id,coalesce(m.user_id,''),coalesce(u.name,''),
              coalesce(a.user_id,''),CASE WHEN t.owner_id=?1 THEN coalesce(u.email,'') ELSE '' END
          FROM members m JOIN trips t ON t.id=m.trip_id
          LEFT JOIN users u ON u.id=m.user_id
          LEFT JOIN trip_access a ON a.trip_id=m.trip_id AND a.user_id=m.user_id
          WHERE m.trip_id=?2 ORDER BY m.id`, account, id)
		if err != nil {
			return "", err
		}
		for members.Next() {
			var member, owner, name, grant, address string
			if err := members.Scan(&member, &owner, &name, &grant, &address); err != nil {
				members.Close()
				return "", err
			}
			if err := enc.Encode([]string{member, owner, name, grant, address}); err != nil {
				members.Close()
				return "", err
			}
		}
		if err := closeRows(members); err != nil {
			return "", err
		}
		// Counts per expense catch a deletion and a new comment elsewhere
		// with the same total. Use the trip and expense indexes, not a scan
		// of other groups' discussions. No comment text is read.
		counts, err := CommentCounts(ctx, q, id)
		if err != nil {
			return "", err
		}
		if err := enc.Encode(counts); err != nil {
			return "", err
		}
	} else {
		rows, err := q.QueryContext(ctx, visibleGroups+`SELECT t.id,t.version,coalesce(p.value,''),coalesce(t.owner_id=?1,0)
            FROM visible v JOIN trips t ON t.id=v.id
            LEFT JOIN app_settings p ON p.key=?2 || t.id ORDER BY t.id`, account, readerPrefix(account))
		if err != nil {
			return "", err
		}
		defer rows.Close()
		for rows.Next() {
			var gid, pref string
			var version int64
			var own bool
			if err := rows.Scan(&gid, &version, &pref, &own); err != nil {
				return "", err
			}
			if err := enc.Encode([]any{gid, version, pref, own}); err != nil {
				return "", err
			}
		}
		if err := rows.Err(); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// Retire only the opaque retry key, with the same lifetime as its group.
// Deleting an expense after a lost acknowledgement must not recreate it
// when another device reconnects. No amounts, notes or receipt bytes here.
func retiredExpenseKey(trip, key string) string {
	digest := sha256.Sum256([]byte(key))
	return settlementKey(trip) + "removed." + hex.EncodeToString(digest[:])
}
func RetiredExpense(ctx context.Context, q db.Querier, trip, key string) (bool, error) {
	var used bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM app_settings WHERE key=?)`, retiredExpenseKey(trip, key)).Scan(&used)
	return used, err
}
func retireExpense(ctx context.Context, q db.Querier, trip, row string) error {
	var key sql.NullString
	err := q.QueryRowContext(ctx, `SELECT client_id FROM expenses WHERE trip_id=? AND id=?`, trip, row).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil || key.String == "" {
		return err
	}
	_, err = q.ExecContext(ctx, `INSERT OR IGNORE INTO app_settings (key,value) VALUES(?, '1')`, retiredExpenseKey(trip, key.String))
	return err
}
