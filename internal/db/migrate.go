package db

import (
	"context"
	"database/sql"
	_ "embed"
	"fmt"

	"github.com/Ulzuhan/tabup/internal/jsstr"
	"github.com/Ulzuhan/tabup/internal/model"
)

// schemaSQL is the CREATE block of migrate() in src/db/index.ts, extracted
// verbatim (indentation included). SQLite keeps the text of every CREATE in
// sqlite_master, so a copy that differed by one space would give a database
// whose schema no longer reads the same as the one Node creates. Do not
// reformat it; change it only together with src/db/index.ts.
//
//go:embed schema.sql
var schemaSQL string

// appliedRepairsSQL is the CREATE inside once(), with its own indentation.
const appliedRepairsSQL = `CREATE TABLE IF NOT EXISTS applied_repairs (
       name TEXT PRIMARY KEY,
       applied_at INTEGER NOT NULL
     )`

// addedColumns are the addColumn() calls of migrate(), in their order.
var addedColumns = []struct{ table, column, definition string }{
	{"trips", "owner_id", "TEXT REFERENCES users(id) ON DELETE SET NULL"},
	{"users", "role", "TEXT NOT NULL DEFAULT 'user'"},
	{"users", "approved_at", "INTEGER"},
	{"users", "oidc_sub", "TEXT"},
	{"expenses", "client_id", "TEXT"},
	{"expenses", "note", "TEXT"},
	{"expenses", "receipt", "TEXT"},
	{"trips", "budget", "REAL"},
	{"members", "former_account", "INTEGER NOT NULL DEFAULT 0"},
	{"trips", "kind", "TEXT NOT NULL DEFAULT 'trip'"},
	{"payments", "client_id", "TEXT"},
	{"members", "user_id", "TEXT REFERENCES users(id) ON DELETE SET NULL"},
	{"invites", "member_id", "TEXT REFERENCES members(id) ON DELETE SET NULL"},
	{"invites", "email", "TEXT"},
	{"expenses", "created_by", "TEXT REFERENCES users(id) ON DELETE SET NULL"},
	{"users", "emoji", "TEXT"},
	{"users", "default_currency", "TEXT NOT NULL DEFAULT 'EUR'"},
	{"users", "pay_to", "TEXT"},
	{"users", "notify_expenses", "INTEGER NOT NULL DEFAULT 1"},
	{"users", "notify_comments", "INTEGER NOT NULL DEFAULT 1"},
	{"users", "notify_settlements", "INTEGER NOT NULL DEFAULT 1"},
	{"payments", "created_by", "TEXT REFERENCES users(id) ON DELETE SET NULL"},
	{"payments", "currency", "TEXT"},
	{"payments", "amount_base", "REAL"},
	{"payments", "rate_available", "INTEGER NOT NULL DEFAULT 1"},
}

// Logf receives the same one-line notices Node prints with console.log while
// migrating.
type Logf func(format string, args ...any)

// Migrate is migrate() from src/db/index.ts: the same statements, in the same
// order, with the same boot repairs. It runs on every start and is idempotent
// by construction, except for the repairs guarded by once(), which run exactly
// once per database and leave a row in applied_repairs.
//
// No DDL may be added here that Node does not run: the two servers take turns
// on the same file, and Node would not know what to do with it.
func Migrate(ctx context.Context, sqlDB *sql.DB, logf Logf) error {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	m := migrator{ctx: ctx, db: sqlDB, logf: logf}
	return m.run()
}

type migrator struct {
	ctx  context.Context
	db   *sql.DB
	logf Logf
}

func (m *migrator) exec(query string, args ...any) (sql.Result, error) {
	return m.db.ExecContext(m.ctx, query, args...)
}

func (m *migrator) run() error {
	if _, err := m.exec(schemaSQL); err != nil {
		return fmt.Errorf("create tables: %w", err)
	}

	// Columns added after the first release.
	for _, c := range addedColumns {
		if err := m.addColumn(c.table, c.column, c.definition); err != nil {
			return err
		}
	}

	// Every payment written before a settle-up could name its own currency was,
	// by definition, in the trip's.
	if _, err := m.exec(`UPDATE payments
        SET currency = COALESCE(currency, (SELECT currency FROM trips WHERE trips.id = payments.trip_id)),
            amount_base = COALESCE(amount_base, amount)
      WHERE currency IS NULL OR amount_base IS NULL`); err != nil {
		return fmt.Errorf("backfill payment currency: %w", err)
	}
	if _, err := m.exec("CREATE INDEX IF NOT EXISTS trips_owner_idx ON trips(owner_id);"); err != nil {
		return err
	}

	// Roles are gone: being in a trip is one fact now.
	if err := m.dropColumn("trip_access", "role"); err != nil {
		return err
	}
	if err := m.dropColumn("invites", "role"); err != nil {
		return err
	}

	for _, stmt := range []string{
		"CREATE UNIQUE INDEX IF NOT EXISTS members_trip_user_idx ON members(trip_id, user_id) WHERE user_id IS NOT NULL;",
		"CREATE UNIQUE INDEX IF NOT EXISTS expenses_client_idx ON expenses(trip_id, client_id) WHERE client_id IS NOT NULL;",
		"CREATE UNIQUE INDEX IF NOT EXISTS payments_client_idx ON payments(trip_id, client_id) WHERE client_id IS NOT NULL;",
	} {
		if _, err := m.exec(stmt); err != nil {
			return err
		}
	}

	if err := m.adoptOrphanTrips(); err != nil {
		return fmt.Errorf("adoptOrphanTrips: %w", err)
	}
	if err := m.seedFirstAdmin(); err != nil {
		return fmt.Errorf("seedFirstAdmin: %w", err)
	}
	if err := m.rebaseAmountsToTripCurrency(); err != nil {
		return fmt.Errorf("rebaseAmountsToTripCurrency: %w", err)
	}
	if err := m.once("access-and-seats", m.reconcileAccessAndSeats); err != nil {
		return fmt.Errorf("access-and-seats: %w", err)
	}

	// Sessions and invitations are cheap to clear and there is no other moment
	// that reliably runs. Date.now() is read for each, as Node does.
	for _, stmt := range []string{
		"DELETE FROM sessions WHERE expires_at < ?",
		"DELETE FROM invites WHERE expires_at < ?",
		"DELETE FROM password_resets WHERE expires_at < ?",
	} {
		if _, err := m.exec(stmt, NowMS()); err != nil {
			return err
		}
	}
	return nil
}

// seedFirstAdmin makes the oldest account the admin and approves every
// existing account, when there is no admin yet.
func (m *migrator) seedFirstAdmin() error {
	var count int
	if err := m.db.QueryRowContext(m.ctx,
		"SELECT COUNT(*) AS count FROM users WHERE role = 'admin'").Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}

	var oldest string
	err := m.db.QueryRowContext(m.ctx, "SELECT id FROM users ORDER BY created_at LIMIT 1").Scan(&oldest)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}

	if _, err := m.exec("UPDATE users SET role = 'admin' WHERE id = ?", oldest); err != nil {
		return err
	}
	if _, err := m.exec("UPDATE users SET approved_at = created_at WHERE approved_at IS NULL"); err != nil {
		return err
	}
	m.logf("Marked the oldest account as admin and approved existing accounts.")
	return nil
}

// adoptOrphanTrips gives ownerless trips to the only account there is.
func (m *migrator) adoptOrphanTrips() error {
	var count int
	if err := m.db.QueryRowContext(m.ctx, "SELECT COUNT(*) AS count FROM users").Scan(&count); err != nil {
		return err
	}
	if count != 1 {
		return nil
	}

	var owner string
	if err := m.db.QueryRowContext(m.ctx, "SELECT id FROM users LIMIT 1").Scan(&owner); err != nil {
		return err
	}
	res, err := m.exec("UPDATE trips SET owner_id = ? WHERE owner_id IS NULL", owner)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		m.logf("Adopted %d ownerless trip(s) into the only account.", n)
	}
	return nil
}

// rebaseAmountsToTripCurrency moves stored amounts from euros to each trip's
// own currency, on databases that still have expenses.amount_eur.
func (m *migrator) rebaseAmountsToTripCurrency() error {
	has, err := m.hasColumn("expenses", "amount_eur")
	if err != nil || !has {
		return err
	}

	if err := m.addColumn("expenses", "amount_base", "REAL"); err != nil {
		return err
	}

	changes := func(query string) (int64, error) {
		res, err := m.exec(query)
		if err != nil {
			return 0, err
		}
		return res.RowsAffected()
	}
	exact, err := changes(`UPDATE expenses SET amount_base = amount
         WHERE amount_base IS NULL
           AND currency = (SELECT currency FROM trips WHERE trips.id = expenses.trip_id)`)
	if err != nil {
		return err
	}
	euroTrips, err := changes(`UPDATE expenses SET amount_base = amount_eur
         WHERE amount_base IS NULL
           AND (SELECT currency FROM trips WHERE trips.id = expenses.trip_id) = 'EUR'`)
	if err != nil {
		return err
	}
	approximate, err := changes(
		"UPDATE expenses SET amount_base = amount_eur, rate_available = 0 WHERE amount_base IS NULL")
	if err != nil {
		return err
	}

	if total := exact + euroTrips + approximate; total > 0 {
		m.logf("Rebased %d expense(s) to their trip's currency "+
			"(%d exact, %d already in euros, %d approximate).", total, exact, euroTrips, approximate)
	}

	_, err = m.exec("ALTER TABLE expenses DROP COLUMN amount_eur")
	return err
}

// once runs a repair against the data that needed it, and never again.
func (m *migrator) once(name string, repair func() error) error {
	if _, err := m.exec(appliedRepairsSQL); err != nil {
		return err
	}
	var one int
	err := m.db.QueryRowContext(m.ctx, "SELECT 1 FROM applied_repairs WHERE name = ?", name).Scan(&one)
	if err == nil {
		return nil
	}
	if err != sql.ErrNoRows {
		return err
	}

	if err := repair(); err != nil {
		return err
	}
	_, err = m.exec("INSERT INTO applied_repairs (name, applied_at) VALUES (?, ?)", name, NowMS())
	return err
}

// reconcileAccessAndSeats applies "being in a trip is one fact" to the trips
// that predate the rule. Run through once(): repeating it would be an undo.
func (m *migrator) reconcileAccessAndSeats() error {
	letIn, err := m.exec(`INSERT OR IGNORE INTO trip_access (trip_id, user_id, created_at)
         SELECT m.trip_id, m.user_id, ?
           FROM members m
           JOIN trips t ON t.id = m.trip_id
          WHERE m.user_id IS NOT NULL
            AND m.user_id <> COALESCE(t.owner_id, '')`, NowMS())
	if err != nil {
		return err
	}
	granted, _ := letIn.RowsAffected()

	type unseatedRow struct{ tripID, userID, name string }
	rows, err := m.db.QueryContext(m.ctx, `SELECT a.trip_id AS tripId, a.user_id AS userId, u.name AS name
         FROM trip_access a
         JOIN users u ON u.id = a.user_id
        WHERE NOT EXISTS (
                SELECT 1 FROM members m
                 WHERE m.trip_id = a.trip_id AND m.user_id = a.user_id)`)
	if err != nil {
		return err
	}
	var unseated []unseatedRow
	for rows.Next() {
		var r unseatedRow
		if err := rows.Scan(&r.tripID, &r.userID, &r.name); err != nil {
			rows.Close()
			return err
		}
		unseated = append(unseated, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	exists := func(query string, args ...any) (bool, error) {
		var one int
		err := m.db.QueryRowContext(m.ctx, query, args...).Scan(&one)
		if err == sql.ErrNoRows {
			return false, nil
		}
		return err == nil, err
	}

	seated, asked := 0, 0
	for _, row := range unseated {
		free, err := exists("SELECT 1 FROM members WHERE trip_id = ? AND user_id IS NULL LIMIT 1", row.tripID)
		if err != nil {
			return err
		}
		if free {
			asked++
			continue
		}
		var count int
		if err := m.db.QueryRowContext(m.ctx,
			"SELECT COUNT(*) AS count FROM members WHERE trip_id = ?", row.tripID).Scan(&count); err != nil {
			return err
		}
		name := jsstr.Slice(row.name, 50)
		for n := 2; ; n++ {
			taken, err := exists(
				"SELECT 1 FROM members WHERE trip_id = ? AND lower(name) = lower(?) LIMIT 1", row.tripID, name)
			if err != nil {
				return err
			}
			if !taken {
				break
			}
			name = fmt.Sprintf("%s %d", jsstr.Slice(row.name, 46), n)
		}
		var next int64
		if err := m.db.QueryRowContext(m.ctx,
			"SELECT COALESCE(MAX(position), -1) + 1 AS next FROM members WHERE trip_id = ?", row.tripID).Scan(&next); err != nil {
			return err
		}
		if _, err := m.exec(
			"INSERT INTO members (id, trip_id, name, emoji, position, user_id) VALUES (?, ?, ?, ?, ?, ?)",
			NewID(), row.tripID, name, model.Emojis[count%len(model.Emojis)], next, row.userID); err != nil {
			return err
		}
		seated++
	}

	if granted > 0 || seated > 0 || asked > 0 {
		m.logf("Access and seats reconciled: %d granted access, %d seated, "+
			"%d left for the trip to ask about.", granted, seated, asked)
	}
	return nil
}

func (m *migrator) hasColumn(table, column string) (bool, error) {
	rows, err := m.db.QueryContext(m.ctx, fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return false, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return false, err
	}
	found := false
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return false, err
		}
		for i, c := range cols {
			if c == "name" && fmt.Sprint(asString(vals[i])) == column {
				found = true
			}
		}
	}
	return found, rows.Err()
}

func asString(v any) string {
	switch t := v.(type) {
	case []byte:
		return string(t)
	case string:
		return t
	default:
		return fmt.Sprint(t)
	}
}

// addColumn: ALTER TABLE ADD COLUMN is not idempotent, so check first.
func (m *migrator) addColumn(table, column, definition string) error {
	has, err := m.hasColumn(table, column)
	if err != nil || has {
		return err
	}
	if _, err := m.exec(fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", table, column, definition)); err != nil {
		return fmt.Errorf("add %s.%s: %w", table, column, err)
	}
	return nil
}

// dropColumn: dropping a column that is not there is an error.
func (m *migrator) dropColumn(table, column string) error {
	has, err := m.hasColumn(table, column)
	if err != nil || !has {
		return err
	}
	if _, err := m.exec(fmt.Sprintf("ALTER TABLE %s DROP COLUMN %s", table, column)); err != nil {
		return fmt.Errorf("drop %s.%s: %w", table, column, err)
	}
	return nil
}
