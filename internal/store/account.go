package store

import (
	"context"
	"database/sql"
	"errors"
	"sort"

	"github.com/Ulzuhan/tabup/internal/db"
)

// AccountDeletion is what deleteAccount() returns.
type AccountDeletion struct {
	HandedOver   int `json:"handedOver"`
	TripsDeleted int `json:"tripsDeleted"`
	SeatsKept    int `json:"seatsKept"`
}

// DeleteAccount is deleteAccount(): closing an account for good.
//
// Trips it owns go to whoever else has been in them longest, and are deleted
// only when there is nobody to hand them to. Its seats in other people's
// trips stay, marked as belonging to an account that is gone, so they are
// never offered to the next person through the door. The cascade does the
// rest (sessions, grants, recurring costs; authorship goes null). If it was
// the only admin, the role passes to the oldest account left.
func DeleteAccount(ctx context.Context, sqlDB *sql.DB, userID string) (AccountDeletion, error) {
	var out AccountDeletion
	rows, err := sqlDB.QueryContext(ctx, `SELECT "id" FROM "trips" WHERE "trips"."owner_id" = ?`, userID)
	if err != nil {
		return out, err
	}
	var owned []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return out, err
		}
		owned = append(owned, id)
	}
	if err := closeRows(rows); err != nil {
		return out, err
	}

	for _, id := range owned {
		// Longest-standing first.
		var heir string
		err := sqlDB.QueryRowContext(ctx, `SELECT "members"."id" FROM "members"
			INNER JOIN "trip_access" ON ("trip_access"."trip_id" = "members"."trip_id"
				AND "trip_access"."user_id" = "members"."user_id")
			WHERE ("members"."trip_id" = ? AND "members"."user_id" IS NOT NULL AND "members"."user_id" <> ?)
			ORDER BY "trip_access"."created_at" ASC`, id, userID).Scan(&heir)
		switch {
		case err == nil:
			if _, err := TransferOwnership(ctx, sqlDB, id, heir); err != nil {
				return out, err
			}
			out.HandedOver++
		case errors.Is(err, sql.ErrNoRows):
			if _, err := DeleteTrip(ctx, sqlDB, id); err != nil {
				return out, err
			}
			out.TripsDeleted++
		default:
			return out, err
		}
	}

	// Marked before the delete, which is what nulls user_id.
	res, err := sqlDB.ExecContext(ctx, `UPDATE "members" SET "former_account" = ? WHERE "members"."user_id" = ?`,
		1, userID)
	if err != nil {
		return out, err
	}
	kept, err := res.RowsAffected()
	if err != nil {
		return out, err
	}
	out.SeatsKept = int(kept)

	var role string
	err = sqlDB.QueryRowContext(ctx, `SELECT "role" FROM "users" WHERE "users"."id" = ?`, userID).Scan(&role)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	wasAdmin := role == "admin"

	if err := db.InTx(ctx, sqlDB, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM app_settings WHERE key IN (SELECT 'tabup.pause.v1.'||id FROM recurring WHERE user_id=?)`, userID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM app_settings WHERE key GLOB ?`, readerPrefix(userID)+"*"); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM "users" WHERE "users"."id" = ?`, userID)
		return err
	}); err != nil {
		return out, err
	}

	// The admin role does not leave with the account either.
	if wasAdmin {
		var other string
		err := sqlDB.QueryRowContext(ctx, `SELECT "id" FROM "users" WHERE "users"."role" = ?`, "admin").Scan(&other)
		if errors.Is(err, sql.ErrNoRows) {
			var heir string
			err := sqlDB.QueryRowContext(ctx, `SELECT "id" FROM "users" ORDER BY "users"."created_at" ASC`).Scan(&heir)
			if err == nil {
				if _, err := sqlDB.ExecContext(ctx, `UPDATE "users" SET "role" = ? WHERE "users"."id" = ?`,
					"admin", heir); err != nil {
					return out, err
				}
			} else if !errors.Is(err, sql.ErrNoRows) {
				return out, err
			}
		} else if err != nil {
			return out, err
		}
	}
	return out, nil
}

// RecurringItem is an entry of listRecurring().
type RecurringItem struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Amount      float64 `json:"amount"`
	Currency    string  `json:"currency"`
	AmountBase  float64 `json:"amountBase"`
	Period      string  `json:"period"`
	ChargeDay   int64   `json:"chargeDay"`
	ChargeMonth *int64  `json:"chargeMonth"`
	Category    string  `json:"category"`
	StartedAt   int64   `json:"startedAt"`
	EndedAt     *int64  `json:"endedAt"`
	PausedAt    *int64  `json:"pausedAt,omitempty"`
	Note        *string `json:"note"`
}

// ListRecurring is listRecurring(): one account's recurring costs, active
// first, then by what they cost.
func ListRecurring(ctx context.Context, q db.Querier, userID string) ([]RecurringItem, error) {
	rows, err := q.QueryContext(ctx, `SELECT "id", "name", "amount", "currency", "amount_base", "period",
			"charge_day", "charge_month", "category", "started_at", "ended_at", "note",
         (SELECT CAST(value AS INTEGER) FROM app_settings WHERE key='tabup.pause.v1.'||recurring.id)
		FROM "recurring" WHERE "recurring"."user_id" = ?`, userID)
	if err != nil {
		return nil, err
	}
	out := []RecurringItem{}
	for rows.Next() {
		var r RecurringItem
		var month, ended sql.NullInt64
		var note sql.NullString
		if err := rows.Scan(&r.ID, &r.Name, &r.Amount, &r.Currency, &r.AmountBase, &r.Period, &r.ChargeDay,
			&month, &r.Category, &r.StartedAt, &ended, &note, &r.PausedAt); err != nil {
			rows.Close()
			return nil, err
		}
		switch r.Period {
		case "weekly", "monthly", "quarterly", "yearly":
		default:
			r.Period = "monthly"
		}
		if month.Valid {
			m := month.Int64
			r.ChargeMonth = &m
		}
		if ended.Valid {
			e := ended.Int64
			r.EndedAt = &e
		}
		r.Note = strPtr(note)
		out = append(out, r)
	}
	if err := closeRows(rows); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool {
		ai, aj := 0, 0
		if out[i].EndedAt != nil {
			ai = 1
		}
		if out[j].EndedAt != nil {
			aj = 1
		}
		if ai != aj {
			return ai < aj
		}
		return out[j].AmountBase-out[i].AmountBase < 0
	})
	return out, nil
}
