// Package db opens TabUp's SQLite file and brings its schema up to date.
//
// It is the Go side of src/db/index.ts and has to stay interchangeable with it:
// the Node server and this binary open the very same file, in both directions,
// so nothing here may write a shape or a value that the other one would not.
//
//   - Timestamps are milliseconds since the epoch (Date.now()).
//   - Booleans are INTEGER 0/1.
//   - Amounts are REAL.
//   - Ids are 32 lowercase hex characters (16 random bytes).
//
// There is exactly one *sql.DB with exactly one connection. SQLite has one
// writer anyway, and a single connection means a transaction can never wait on
// a second connection of the same process. The flip side: while a *sql.Tx is
// open, every statement must go through that Tx. A query on the *sql.DB from
// inside a transaction blocks forever waiting for the only connection.
package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Querier is what *sql.DB, *sql.Tx and *sql.Conn have in common. Functions that
// can run inside or outside a transaction take one of these.
type Querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// DefaultPath is where Node puts the database when TABUP_DB is not set,
// relative to the working directory.
var DefaultPath = filepath.Join("data", "tabup.db")

// ResolvePath turns the TABUP_DB value into an absolute path the way
// `resolve(process.cwd(), TABUP_DB?.trim() || "data/tabup.db")` does.
func ResolvePath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		p = DefaultPath
	}
	return filepath.Abs(p)
}

// Open opens (creating if needed) the database at path with the same
// connection settings as src/db/index.ts. It does not migrate: call Migrate.
//
// The pragmas go in the DSN so that they apply to every connection the pool
// ever opens, not only to the first one: busy_timeout and foreign_keys are per
// connection, and database/sql replaces a connection it considers broken.
//
// synchronous=NORMAL is not a choice made here: better-sqlite3 is compiled with
// SQLITE_DEFAULT_WAL_SYNCHRONOUS=1, so that is what the Node server has always
// run with in WAL mode.
func Open(path string) (*sql.DB, error) {
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, fmt.Errorf("create the database directory: %w", err)
		}
	}
	dsn := path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)" +
		"&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open the database: %w", err)
	}
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	sqlDB.SetConnMaxLifetime(0)
	sqlDB.SetConnMaxIdleTime(0)
	if err := sqlDB.Ping(); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("the database does not answer: %w", err)
	}
	return sqlDB, nil
}

// NowMS is Date.now(): milliseconds since the Unix epoch.
func NowMS() int64 { return time.Now().UnixMilli() }

// NewID is randomBytes(16).toString("hex"): the id format of every row Node
// creates (users, trips, members, expenses, error_log...).
func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand does not fail on any supported platform; if it ever did,
		// carrying on with a predictable id would be worse than stopping.
		panic(fmt.Sprintf("crypto/rand: %v", err))
	}
	return hex.EncodeToString(b[:])
}

// Bool is how a boolean is stored: INTEGER 0/1.
func Bool(v bool) int {
	if v {
		return 1
	}
	return 0
}

// InTx runs fn inside a transaction, committing when it returns nil and
// rolling back otherwise. Inside fn, use tx and nothing else (see the package
// comment).
func InTx(ctx context.Context, sqlDB *sql.DB, fn func(tx *sql.Tx) error) error {
	tx, err := sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}
