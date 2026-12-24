package recurring

import (
	"cmp"
	"context"
	"database/sql"
	"slices"

	"github.com/Ulzuhan/tabup/internal/db"
)

// Input is RecurringInput: a validated row, amountBase already converted.
type Input struct {
	Name        string
	Amount      float64
	Currency    string
	AmountBase  float64
	Period      string
	ChargeDay   int64
	ChargeMonth *int64
	Category    string
	StartedAt   int64
	EndedAt     *int64
	Note        *string
}

const columns = `id, name, amount, currency, amount_base, period, charge_day, charge_month, category, started_at, ended_at, note,
    (SELECT CAST(value AS INTEGER) FROM app_settings WHERE key='tabup.pause.v1.'||recurring.id)`

// List is listRecurring(userId): active first, then by what they cost per
// month (amount_base, descending); otherwise in the order SQLite returns
// them, as the stable sort in Node left it.
func List(ctx context.Context, q db.Querier, userID string) ([]Item, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+columns+` FROM recurring WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Item{}
	for rows.Next() {
		it, err := scan(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortStableFunc(items, func(a, b Item) int {
		if c := cmp.Compare(ended(a), ended(b)); c != 0 {
			return c
		}
		return cmp.Compare(b.AmountBase, a.AmountBase)
	})
	return items, nil
}

func ended(it Item) int {
	if it.EndedAt == nil && it.PausedAt == nil {
		return 0
	}
	return 1
}

type scanner interface{ Scan(dest ...any) error }

// scan is toRecurring(): an unknown period reads as monthly.
func scan(r scanner) (Item, error) {
	var it Item
	var chargeMonth, endedAt sql.NullFloat64
	var note sql.NullString
	if err := r.Scan(&it.ID, &it.Name, &it.Amount, &it.Currency, &it.AmountBase, &it.Period, &it.ChargeDay,
		&chargeMonth, &it.Category, &it.StartedAt, &endedAt, &note, &it.PausedAt); err != nil {
		return it, err
	}
	if !slices.Contains(Periods, it.Period) {
		it.Period = "monthly"
	}
	if chargeMonth.Valid {
		it.ChargeMonth = &chargeMonth.Float64
	}
	if endedAt.Valid {
		it.EndedAt = &endedAt.Float64
	}
	if note.Valid {
		it.Note = &note.String
	}
	return it, nil
}

// Add is addRecurring(): the new row read back, or nil if it is not there.
func Add(ctx context.Context, q db.Querier, userID string, in Input) (*Item, error) {
	id := db.NewID()
	_, err := q.ExecContext(ctx, `INSERT INTO recurring
		(id, user_id, name, amount, currency, amount_base, period, charge_day, charge_month, category, started_at, ended_at, note, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, userID, in.Name, in.Amount, in.Currency, in.AmountBase, in.Period, in.ChargeDay, in.ChargeMonth,
		in.Category, in.StartedAt, in.EndedAt, in.Note, db.NowMS())
	if err != nil {
		return nil, err
	}
	it, err := scan(q.QueryRowContext(ctx, `SELECT `+columns+` FROM recurring WHERE id = ?`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &it, nil
}

// Update is updateRecurring(): every field of the input, on the caller's
// own row only. False when there is no such row of theirs.
func Update(ctx context.Context, q db.Querier, userID, id string, in Input) (bool, error) {
	res, err := q.ExecContext(ctx, `UPDATE recurring SET name = ?, amount = ?, currency = ?, amount_base = ?,
		period = ?, charge_day = ?, charge_month = ?, category = ?, started_at = ?, ended_at = ?, note = ?
		WHERE id = ? AND user_id = ?`,
		in.Name, in.Amount, in.Currency, in.AmountBase, in.Period, in.ChargeDay, in.ChargeMonth, in.Category,
		in.StartedAt, in.EndedAt, in.Note, id, userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// Delete is deleteRecurring(). id is bound as the request carried it (a
// string or a number), as Drizzle bound it.
func Delete(ctx context.Context, sqlDB *sql.DB, userID string, id any) (bool, error) {
	var deleted bool
	err := db.InTx(ctx, sqlDB, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM recurring WHERE id = ? AND user_id = ?`, id, userID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n == 0 {
			return err
		}
		deleted = true
		_, err = tx.ExecContext(ctx, `DELETE FROM app_settings WHERE key='tabup.pause.v1.'||?`, id)
		return err
	})
	return deleted && err == nil, err
}

// SetPaused changes only the projection. Keep the original cost, FX quote,
// planned end and start date intact, including across an older deployment.
func SetPaused(ctx context.Context, sqlDB *sql.DB, userID, id string, paused bool) (bool, error) {
	var found bool
	err := db.InTx(ctx, sqlDB, func(tx *sql.Tx) error {
		var one int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM recurring WHERE id=? AND user_id=?`, id, userID).Scan(&one)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		if paused {
			_, err = tx.ExecContext(ctx, `INSERT INTO app_settings (key,value) VALUES ('tabup.pause.v1.'||?,?) ON CONFLICT(key) DO NOTHING`, id, db.NowMS())
		} else {
			_, err = tx.ExecContext(ctx, `DELETE FROM app_settings WHERE key='tabup.pause.v1.'||?`, id)
		}
		return err
	})
	return found && err == nil, err
}
