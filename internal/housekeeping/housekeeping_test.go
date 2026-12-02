package housekeeping

import (
	"bytes"
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ulzuhan/tabup/internal/db"
)

func TestSweep(t *testing.T) {
	dir := t.TempDir()
	sqlDB, err := db.Open(filepath.Join(dir, "tabup.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	ctx := context.Background()
	if err := db.Migrate(ctx, sqlDB, nil); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ms := now.UnixMilli()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := sqlDB.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO users (id, email, name, password_hash, created_at) VALUES ('u', 'u@x', 'U', 'x', 0)`)
	exec(`INSERT INTO sessions (token_hash, user_id, created_at, expires_at) VALUES ('old', 'u', 0, ?), ('live', 'u', 0, ?)`, ms-1, ms+60_000)
	trip := "0123456789abcdef0123456789abcdef"
	exec(`INSERT INTO trips (id, name, created_at, updated_at) VALUES (?, 'T', 0, 0)`, trip)
	exec(`INSERT INTO invites (token, trip_id, created_at, expires_at) VALUES ('gone', ?, 0, ?)`, trip, ms-1)
	exec(`INSERT INTO members (id, trip_id, name) VALUES ('m', ?, 'M')`, trip)
	exec(`INSERT INTO expenses (id, trip_id, description, amount, currency, amount_base, paid_by, date, receipt)
		VALUES ('e', ?, 'd', 1, 'EUR', 1, 'm', 0, 'kept.jpg')`, trip)

	receipts := filepath.Join(dir, "receipts")
	write := func(rel string, age time.Duration) {
		p := filepath.Join(receipts, rel)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(p, now.Add(-age), now.Add(-age))
	}
	write(trip+"/kept.jpg", 48*time.Hour)           // referenced: never touched
	write(trip+"/orphan.jpg", 7*time.Hour)          // orphaned and old: goes
	write(trip+"/fresh.jpg", time.Hour)             // orphaned but recent: stays
	write("deadbeefdeadbeef/old.jpg", 30*time.Hour) // a deleted trip: file and folder go
	_ = os.MkdirAll(filepath.Join(receipts, trip, "subdir"), 0o755)

	var out bytes.Buffer
	var logged []string
	s := &Sweeper{DB: sqlDB, ReceiptsDir: receipts, Logger: log.New(&out, "", 0),
		LogError: func(_ context.Context, c string, f any) { logged = append(logged, c) }}
	s.Sweep(ctx)

	if len(logged) != 0 {
		t.Fatalf("logged %v", logged)
	}
	if got := strings.TrimSpace(out.String()); got != "[housekeeping] 2 expired row(s), 2 orphaned photo(s)" {
		t.Errorf("printed %q", got)
	}
	for rel, exists := range map[string]bool{
		trip + "/kept.jpg": true, trip + "/orphan.jpg": false, trip + "/fresh.jpg": true,
		"deadbeefdeadbeef": false, trip + "/subdir": true,
	} {
		if _, err := os.Stat(filepath.Join(receipts, rel)); (err == nil) != exists {
			t.Errorf("%s exists=%v", rel, err == nil)
		}
	}
	var n int
	_ = sqlDB.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&n)
	if n != 1 {
		t.Errorf("%d sessions left", n)
	}

	// Nothing to do prints nothing; no receipts folder is not an error.
	out.Reset()
	(&Sweeper{DB: sqlDB, ReceiptsDir: filepath.Join(dir, "nowhere"), Logger: log.New(&out, "", 0)}).Sweep(ctx)
	if out.Len() != 0 {
		t.Errorf("printed %q", out.String())
	}

	// A broken database is recorded, not thrown.
	sqlDB.Close()
	s.Sweep(ctx)
	if len(logged) != 1 || logged[0] != "housekeeping" {
		t.Errorf("logged %v", logged)
	}
}

func TestRunStopsWithItsContext(t *testing.T) {
	sqlDB, err := db.Open(filepath.Join(t.TempDir(), "tabup.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	_ = db.Migrate(context.Background(), sqlDB, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { (&Sweeper{DB: sqlDB}).Run(ctx); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop")
	}
}
