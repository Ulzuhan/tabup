package db

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The golden file is the schema that the Node server (0.7.8, d193f17) writes
// into an empty database, dumped with dumpSchema. It was produced with:
//
//	npm run build
//	TABUP_DB=/tmp/x/tabup.db HOSTNAME=127.0.0.1 PORT=3931 node .next/standalone/server.js
//	curl http://127.0.0.1:3931/login   # the first request imports src/db and migrates
//	TABUP_SCHEMA_FROM=/tmp/x/tabup.db go test ./internal/db -run TestWriteGoldenFromNode
//
// Comparing against it, rather than against a list written here, is the point:
// it is what proves that a database this binary creates is the one Node
// creates, down to the text SQLite keeps for every CREATE.
const goldenPath = "testdata/schema.golden"

func TestWriteGoldenFromNode(t *testing.T) {
	from := os.Getenv("TABUP_SCHEMA_FROM")
	if from == "" {
		t.Skip("set TABUP_SCHEMA_FROM to a database freshly migrated by Node to rewrite the golden file")
	}
	sqlDB, err := sql.Open("sqlite", "file:"+from+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	dump, err := dumpSchema(context.Background(), sqlDB)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(goldenPath, []byte(dump), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMigrateMatchesNodeSchema(t *testing.T) {
	want, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sqlDB, err := Open(filepath.Join(t.TempDir(), "tabup.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()

	// Twice: every start migrates, and the second run must change nothing.
	for i := range 2 {
		if err := Migrate(ctx, sqlDB, t.Logf); err != nil {
			t.Fatalf("migrate #%d: %v", i+1, err)
		}
		got, err := dumpSchema(ctx, sqlDB)
		if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Fatalf("schema after migrate #%d differs from Node's:\n%s", i+1, diff(string(want), got))
		}
	}

	var mode string
	if err := sqlDB.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Errorf("journal_mode = %q (%v), want wal", mode, err)
	}
	var fk, busy int
	if err := sqlDB.QueryRow("PRAGMA foreign_keys").Scan(&fk); err != nil || fk != 1 {
		t.Errorf("foreign_keys = %d (%v), want 1", fk, err)
	}
	if err := sqlDB.QueryRow("PRAGMA busy_timeout").Scan(&busy); err != nil || busy != 5000 {
		t.Errorf("busy_timeout = %d (%v), want 5000", busy, err)
	}
}

// A repair guarded by once() must not run on the second boot: that is the
// difference between fixing data once and undoing people's decisions on every
// restart (test-restart.mjs pins the same thing over HTTP).
func TestAccessAndSeatsRunsOnce(t *testing.T) {
	ctx := context.Background()
	sqlDB, err := Open(filepath.Join(t.TempDir(), "tabup.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	if err := Migrate(ctx, sqlDB, nil); err != nil {
		t.Fatal(err)
	}

	// A linked member without access: exactly what the repair would let in.
	now := NowMS()
	mustExec(t, sqlDB, `INSERT INTO users (id, email, name, password_hash, created_at, role, approved_at)
		VALUES ('u1', 'a@example.com', 'A', 'x', ?, 'admin', ?), ('u2', 'b@example.com', 'B', 'x', ?, 'user', ?)`,
		now, now, now+1, now+1)
	mustExec(t, sqlDB, `INSERT INTO trips (id, name, created_at, updated_at, owner_id) VALUES ('t1', 'T', ?, ?, 'u1')`, now, now)
	mustExec(t, sqlDB, `INSERT INTO members (id, trip_id, name, user_id) VALUES ('m2', 't1', 'B', 'u2')`)

	if err := Migrate(ctx, sqlDB, nil); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := sqlDB.QueryRow("SELECT COUNT(*) FROM trip_access").Scan(&n); err != nil || n != 0 {
		t.Fatalf("the repair ran again on the second boot: %d rows in trip_access (%v)", n, err)
	}
	if err := sqlDB.QueryRow("SELECT COUNT(*) FROM applied_repairs").Scan(&n); err != nil || n != 1 {
		t.Fatalf("applied_repairs has %d rows (%v), want 1", n, err)
	}
}

// On a database where the repair never ran, it runs: lets the linked member
// in and seats the account that had access without a seat.
func TestAccessAndSeatsRepairs(t *testing.T) {
	ctx := context.Background()
	sqlDB, err := Open(filepath.Join(t.TempDir(), "tabup.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	if err := Migrate(ctx, sqlDB, nil); err != nil {
		t.Fatal(err)
	}
	now := NowMS()
	mustExec(t, sqlDB, "DELETE FROM applied_repairs")
	mustExec(t, sqlDB, `INSERT INTO users (id, email, name, password_hash, created_at, role, approved_at)
		VALUES ('u1', 'a@example.com', 'A', 'x', ?, 'admin', ?),
		       ('u2', 'b@example.com', 'B', 'x', ?, 'user', ?),
		       ('u3', 'c@example.com', 'Ana', 'x', ?, 'user', ?)`, now, now, now+1, now+1, now+2, now+2)
	mustExec(t, sqlDB, `INSERT INTO trips (id, name, created_at, updated_at, owner_id) VALUES ('t1', 'T', ?, ?, 'u1')`, now, now)
	mustExec(t, sqlDB, `INSERT INTO members (id, trip_id, name, position, user_id) VALUES ('m1', 't1', 'ana', 0, 'u1'), ('m2', 't1', 'B', 1, 'u2')`)
	mustExec(t, sqlDB, `INSERT INTO trip_access (trip_id, user_id, created_at) VALUES ('t1', 'u3', ?)`, now)

	if err := Migrate(ctx, sqlDB, t.Logf); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := sqlDB.QueryRow("SELECT COUNT(*) FROM trip_access WHERE user_id = 'u2'").Scan(&n); err != nil || n != 1 {
		t.Errorf("linked member not let in: %d (%v)", n, err)
	}
	var name, emoji string
	var pos int
	if err := sqlDB.QueryRow("SELECT name, emoji, position FROM members WHERE user_id = 'u3'").Scan(&name, &emoji, &pos); err != nil {
		t.Fatalf("unseated account not seated: %v", err)
	}
	// "Ana" collides with "ana" (SQLite lower()), so the seat is "Ana 2"; two
	// seats existed, so the emoji is the third one and the position is 2.
	if name != "Ana 2" || pos != 2 || emoji != "🤠" {
		t.Errorf("seat = %q %q %d, want \"Ana 2\" 🤠 2", name, emoji, pos)
	}
}

func mustExec(t *testing.T, sqlDB *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := sqlDB.Exec(query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// dumpSchema renders everything about a database's shape that matters for
// compatibility, in a stable order: every sqlite_master entry with its SQL
// text, every table's columns, every table's indexes, and which once()
// repairs are recorded (names only; the time is the boot's).
func dumpSchema(ctx context.Context, sqlDB *sql.DB) (string, error) {
	var b strings.Builder
	b.WriteString("# sqlite_master: type | name | tbl_name | sql\n")
	master, err := queryAll(ctx, sqlDB,
		"SELECT type, name, tbl_name, sql FROM sqlite_master ORDER BY type, name")
	if err != nil {
		return "", err
	}
	var tables []string
	for _, r := range master {
		fmt.Fprintf(&b, "%s | %s | %s | %s\n", r[0], r[1], r[2], r[3])
		if r[0] == "table" {
			tables = append(tables, r[1])
		}
	}
	for _, table := range tables {
		fmt.Fprintf(&b, "\n# table_info(%s): cid | name | type | notnull | dflt_value | pk\n", table)
		cols, err := queryAll(ctx, sqlDB, fmt.Sprintf("PRAGMA table_info(%s)", table))
		if err != nil {
			return "", err
		}
		for _, c := range cols {
			b.WriteString(strings.Join(c, " | ") + "\n")
		}
		fmt.Fprintf(&b, "# index_list(%s): name | unique | origin | partial\n", table)
		idx, err := queryAll(ctx, sqlDB, fmt.Sprintf(
			"SELECT name, \"unique\", origin, partial FROM pragma_index_list('%s') ORDER BY name", table))
		if err != nil {
			return "", err
		}
		for _, i := range idx {
			b.WriteString(strings.Join(i, " | ") + "\n")
		}
	}
	b.WriteString("\n# applied_repairs: name\n")
	repairs, err := queryAll(ctx, sqlDB, "SELECT name FROM applied_repairs ORDER BY name")
	if err != nil {
		return "", err
	}
	for _, r := range repairs {
		b.WriteString(r[0] + "\n")
	}
	return b.String(), nil
}

func queryAll(ctx context.Context, sqlDB *sql.DB, query string) ([][]string, error) {
	rows, err := sqlDB.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	var out [][]string
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		row := make([]string, len(cols))
		for i, v := range vals {
			if v == nil {
				row[i] = "NULL"
			} else {
				row[i] = asString(v)
			}
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func diff(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	var b strings.Builder
	for i := 0; i < max(len(w), len(g)); i++ {
		var wl, gl string
		if i < len(w) {
			wl = w[i]
		}
		if i < len(g) {
			gl = g[i]
		}
		if wl != gl {
			fmt.Fprintf(&b, "line %d\n  node: %q\n  go:   %q\n", i+1, wl, gl)
		}
	}
	return b.String()
}
