package errlog

import (
	"context"
	"errors"
	"io"
	"log"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ulzuhan/tabup/internal/db"
)

func TestRecordCollapsesRepeats(t *testing.T) {
	ctx := context.Background()
	sqlDB, err := db.Open(filepath.Join(t.TempDir(), "tabup.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	if err := db.Migrate(ctx, sqlDB, nil); err != nil {
		t.Fatal(err)
	}
	l := New(sqlDB, log.New(io.Discard, "", 0))

	l.Record(ctx, "POST /api/trips", errors.New("boom"))
	if err := l.Acknowledge(ctx, nil); err != nil {
		t.Fatal(err)
	}
	l.Record(ctx, "POST /api/trips", errors.New("boom"))
	l.Record(ctx, "receipt OCR", "plain string")
	l.Record(ctx, "other", map[string]int{"a": 1})

	entries, err := l.Recent(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("%d entries", len(entries))
	}
	byContext := map[string]Entry{}
	for _, e := range entries {
		byContext[e.Context] = e
	}
	boom := byContext["POST /api/trips"]
	if boom.Count != 2 || boom.AcknowledgedAt != nil || boom.Stack == nil || !strings.Contains(*boom.Stack, "boom") {
		t.Fatalf("repeat: %+v", boom)
	}
	if s := byContext["receipt OCR"]; s.Message != "plain string" || s.Stack != nil {
		t.Fatalf("string: %+v", s)
	}
	if s := byContext["other"]; s.Message != `{"a":1}` {
		t.Fatalf("json: %+v", s)
	}
	if err := l.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if entries, _ := l.Recent(ctx, 100); len(entries) != 0 {
		t.Fatal("not cleared")
	}
}

func TestPrune(t *testing.T) {
	ctx := context.Background()
	sqlDB, err := db.Open(filepath.Join(t.TempDir(), "tabup.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	if err := db.Migrate(ctx, sqlDB, nil); err != nil {
		t.Fatal(err)
	}
	for i := range maxRows + 5 {
		if _, err := sqlDB.Exec(`INSERT INTO error_log (id, context, message, first_seen, last_seen)
			VALUES (?, 'c', ?, ?, ?)`, db.NewID(), i, i, i); err != nil {
			t.Fatal(err)
		}
	}
	l := New(sqlDB, log.New(io.Discard, "", 0))
	l.Record(ctx, "c", "newest")
	var n int
	_ = sqlDB.QueryRow("SELECT COUNT(*) FROM error_log").Scan(&n)
	if n != maxRows {
		t.Fatalf("%d rows, want %d", n, maxRows)
	}
}
