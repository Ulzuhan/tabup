// Package errlog is src/lib/errors.ts: where server failures go, so the admin
// can see them without reading the container's log.
//
// Writing a log entry must never be the reason a request fails, so Record
// swallows its own errors after printing the failure to stderr.
package errlog

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"runtime"
	"strings"

	"github.com/Ulzuhan/tabup/internal/db"
	"github.com/Ulzuhan/tabup/internal/jsstr"
)

// maxRows bounds the table; beyond it the least recently seen go.
const maxRows = 500

// Entry is one row of error_log as the admin API returns it (drizzle's
// camelCase field names, in schema order).
type Entry struct {
	ID             string  `json:"id"`
	Context        string  `json:"context"`
	Message        string  `json:"message"`
	Stack          *string `json:"stack"`
	FirstSeen      int64   `json:"firstSeen"`
	LastSeen       int64   `json:"lastSeen"`
	Count          int64   `json:"count"`
	AcknowledgedAt *int64  `json:"acknowledgedAt"`
}

// Log records failures in error_log.
type Log struct {
	db     *sql.DB
	logger *log.Logger
}

// New returns a Log writing to sqlDB and printing to logger (log.Default()
// when nil).
func New(sqlDB *sql.DB, logger *log.Logger) *Log {
	if logger == nil {
		logger = log.Default()
	}
	return &Log{db: sqlDB, logger: logger}
}

// Record is logError(context, error): print it, then store it, collapsing
// repeats of the same context and message onto one row.
//
// context says what was being attempted ("POST /api/trips/[id]/expense",
// "receipt OCR"); use the same strings as the Node server so a database moved
// between the two keeps counting the same failures together.
func (l *Log) Record(ctx context.Context, context string, failure any) {
	if l == nil {
		log.Printf("[%s] %v", context, failure)
		return
	}
	l.logger.Printf("[%s] %v", context, failure)
	if l.db == nil {
		return
	}
	defer func() { _ = recover() }()

	// Detached from the request: a failure is worth recording even when the
	// request that hit it has been cancelled.
	ctx = contextWithoutCancel(ctx)
	now := db.NowMS()
	stack := trimStack(failure)
	_, err := l.db.ExecContext(ctx, `INSERT INTO error_log
		(id, context, message, stack, first_seen, last_seen, count, acknowledged_at)
		VALUES (?, ?, ?, ?, ?, ?, 1, NULL)
		ON CONFLICT (context, message) DO UPDATE SET
		  last_seen = ?, count = error_log.count + 1, stack = ?, acknowledged_at = NULL`,
		db.NewID(), jsstr.Slice(context, 200), messageOf(failure), stack, now, now, now, stack)
	if err != nil {
		return
	}
	l.prune(ctx)
}

// prune keeps the table at maxRows, dropping the least recently seen.
func (l *Log) prune(ctx context.Context) {
	var n int
	if err := l.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM error_log").Scan(&n); err != nil || n <= maxRows {
		return
	}
	var cutoff int64
	if err := l.db.QueryRowContext(ctx,
		"SELECT last_seen FROM error_log ORDER BY last_seen DESC LIMIT 1 OFFSET ?", maxRows-1).Scan(&cutoff); err != nil {
		return
	}
	_, _ = l.db.ExecContext(ctx, "DELETE FROM error_log WHERE last_seen < ?", cutoff)
}

// Recent is recentErrors(limit): the most recently seen first.
func (l *Log) Recent(ctx context.Context, limit int) ([]Entry, error) {
	rows, err := l.db.QueryContext(ctx, `SELECT id, context, message, stack, first_seen, last_seen, count, acknowledged_at
		FROM error_log ORDER BY last_seen DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Entry{}
	for rows.Next() {
		var e Entry
		var stack sql.NullString
		var ack sql.NullInt64
		if err := rows.Scan(&e.ID, &e.Context, &e.Message, &stack, &e.FirstSeen, &e.LastSeen, &e.Count, &ack); err != nil {
			return nil, err
		}
		if stack.Valid {
			e.Stack = &stack.String
		}
		if ack.Valid {
			e.AcknowledgedAt = &ack.Int64
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Acknowledge is acknowledgeErrors(id): marks one as seen, or every one when
// id is nil. id is whatever the request carried (Node bound it as is).
func (l *Log) Acknowledge(ctx context.Context, id any) error {
	now := db.NowMS()
	if id != nil {
		_, err := l.db.ExecContext(ctx, "UPDATE error_log SET acknowledged_at = ? WHERE id = ?", now, id)
		return err
	}
	_, err := l.db.ExecContext(ctx, "UPDATE error_log SET acknowledged_at = ?", now)
	return err
}

// Clear is clearErrors().
func (l *Log) Clear(ctx context.Context) error {
	_, err := l.db.ExecContext(ctx, "DELETE FROM error_log")
	return err
}

// messageOf is messageOf(): the message of an error, a string as is,
// anything else as JSON; at most 500 UTF-16 units.
func messageOf(v any) string {
	switch t := v.(type) {
	case error:
		return jsstr.Slice(t.Error(), 500)
	case string:
		return jsstr.Slice(t, 500)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return jsstr.Slice(fmt.Sprint(v), 500)
	}
	return jsstr.Slice(string(b), 500)
}

// trimStack stands in for the first lines of a JavaScript stack: Go errors
// carry none, so it is the error's type and message plus the frames that
// called Record, in the same "    at" shape, six lines and 2000 characters
// at most. Only errors get one, as in Node.
func trimStack(v any) *string {
	e, ok := v.(error)
	if !ok {
		return nil
	}
	lines := []string{fmt.Sprintf("%T: %s", e, e.Error())}
	pcs := make([]uintptr, 8)
	n := runtime.Callers(3, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	for len(lines) < 6 {
		f, more := frames.Next()
		if f.Function != "" {
			lines = append(lines, fmt.Sprintf("    at %s (%s:%d)", f.Function, f.File, f.Line))
		}
		if !more {
			break
		}
	}
	s := jsstr.Slice(strings.Join(lines, "\n"), 2000)
	return &s
}

func contextWithoutCancel(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return context.WithoutCancel(ctx)
}
