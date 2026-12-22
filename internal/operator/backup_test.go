package operator

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Ulzuhan/tabup/internal/db"
	"github.com/Ulzuhan/tabup/internal/receipts"
)

// A live-looking install: a migrated database with one trip and two
// expenses, and the receipts folder beside it.
type install struct {
	dir, dbPath, receipts string
	sqlDB                 *sql.DB
}

func newInstall(t *testing.T) *install {
	t.Helper()
	dir := t.TempDir()
	in := &install{dir: dir, dbPath: filepath.Join(dir, "data", "tabup.db"), receipts: filepath.Join(dir, "data", "receipts")}
	sqlDB, err := db.Open(in.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	if err := db.Migrate(context.Background(), sqlDB, nil); err != nil {
		t.Fatal(err)
	}
	in.sqlDB = sqlDB
	in.exec(t, `INSERT INTO trips (id, name, currency, created_at, updated_at) VALUES ('t1', 'Lisboa', 'EUR', 1, 1)`)
	in.exec(t, `INSERT INTO members (id, trip_id, name) VALUES ('m1', 't1', 'Ana')`)
	in.exec(t, `INSERT INTO expenses (id, trip_id, description, amount, currency, amount_base, paid_by, date, receipt)
		VALUES ('e1', 't1', 'Cena', 40, 'EUR', 40, 'm1', 1, 'kept.jpg'),
		       ('e2', 't1', 'Taxi', 12, 'EUR', 12, 'm1', 1, NULL)`)
	return in
}

func (in *install) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := in.sqlDB.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

// photo writes a receipt file whose modification time is age ago.
func (in *install) photo(t *testing.T, trip, name string, age time.Duration) string {
	t.Helper()
	path := filepath.Join(in.receipts, trip, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("jpeg "+name), 0o600); err != nil {
		t.Fatal(err)
	}
	when := time.Now().Add(-age)
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
	return path
}

func (in *install) backup(dest string) (*Backup, *bytes.Buffer, *bytes.Buffer) {
	var out, errOut bytes.Buffer
	return &Backup{DBPath: in.dbPath, ReceiptsDir: in.receipts, DestDir: dest, Keep: 14, Out: &out, Err: &errOut},
		&out, &errOut
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func TestBackupSnapshotIsVerifiedCompressedAndPrivate(t *testing.T) {
	in := newInstall(t)
	in.exec(t, "UPDATE expenses SET receipt = NULL") // No stored photos in this installation.
	// A write still in the -wal, not checkpointed: a copy of the .db file
	// alone would miss it, the backup API must not.
	in.exec(t, `INSERT INTO trips (id, name, currency, created_at, updated_at) VALUES ('t2', 'Oporto', 'EUR', 2, 2)`)
	if !exists(in.dbPath + "-wal") {
		t.Fatal("expected the test database to be in WAL mode with a -wal file")
	}

	dest := filepath.Join(in.dir, "backups", "nested")
	b, out, errOut := in.backup(dest)
	b.Now = func() time.Time { return time.Date(2026, 12, 2, 6, 42, 13, 0, time.UTC) }
	if err := b.Run(context.Background()); err != nil {
		t.Fatalf("run: %v (stderr %q)", err, errOut)
	}

	// No receipts folder yet, so no photo archive: just the snapshot.
	if got := strings.Join(names(t, dest), ","); got != "tabup-2026-12-02T06-42-13.db.gz" {
		t.Fatalf("destination holds %v", got)
	}
	gz := filepath.Join(dest, "tabup-2026-12-02T06-42-13.db.gz")
	for _, leftover := range []string{"", "-wal", "-shm"} {
		if exists(strings.TrimSuffix(gz, ".gz") + leftover) {
			t.Errorf("uncompressed snapshot%s left behind", leftover)
		}
	}
	if runtime.GOOS != "windows" {
		for _, path := range []string{gz, dest} {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if perm := info.Mode().Perm(); perm&0o077 != 0 {
				t.Errorf("%s is %v, want private", path, perm)
			}
		}
	}
	if !strings.Contains(out.String(), gz+" — 2 trips, 2 expenses, ") || !strings.Contains(out.String(), " KiB") {
		t.Fatalf("log: %q", out)
	}
	if !strings.HasPrefix(out.String(), "[2026-12-02T06:42:13.000Z] ") {
		t.Fatalf("log line is not stamped like the script's: %q", out)
	}

	// Restore it the documented way (gunzip over a database file) and read it.
	restored := filepath.Join(in.dir, "restored.db")
	f, err := os.Open(gz)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(zr)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(restored, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	copyDB, err := db.Open(restored)
	if err != nil {
		t.Fatal(err)
	}
	defer copyDB.Close()
	var trips int
	if err := copyDB.QueryRow("SELECT COUNT(*) FROM trips").Scan(&trips); err != nil || trips != 2 {
		t.Fatalf("restored snapshot: %d trips, %v", trips, err)
	}
	var integrity string
	if err := copyDB.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("restored snapshot integrity: %q %v", integrity, err)
	}
}

func TestBackupPhotosTravelAndOrphansAreSwept(t *testing.T) {
	in := newInstall(t)
	kept := in.photo(t, "t1", "kept.jpg", 72*time.Hour)       // an expense points at it
	orphan := in.photo(t, "t1", "orphan.jpg", 25*time.Hour)   // nobody does, for over a day
	scanning := in.photo(t, "t1", "scanning.jpg", time.Hour)  // nobody does yet: a form still open
	gone := in.photo(t, "gone-trip", "old.jpg", 48*time.Hour) // a deleted trip's leftovers
	if err := os.WriteFile(filepath.Join(in.receipts, "stray.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(in.dir, "backups")
	b, out, errOut := in.backup(dest)
	if err := b.Run(context.Background()); err != nil {
		t.Fatalf("run: %v (stderr %q)", err, errOut)
	}
	for path, want := range map[string]bool{kept: true, orphan: false, scanning: true, gone: false} {
		if exists(path) != want {
			t.Errorf("%s: exists=%v, want %v", path, !want, want)
		}
	}
	if !exists(filepath.Join(in.receipts, "stray.txt")) {
		t.Error("a file outside any trip folder was removed")
	}
	if !strings.Contains(out.String(), "removed 2 orphaned photos") {
		t.Errorf("log: %q", out)
	}

	// The archive is `tar -czf … -C data receipts`: named from receipts/.
	var archive string
	for _, name := range names(t, dest) {
		if strings.HasPrefix(name, "receipts-") && strings.HasSuffix(name, ".tar.gz") {
			archive = filepath.Join(dest, name)
		}
	}
	if archive == "" {
		t.Fatalf("no photo archive in %v", names(t, dest))
	}
	if info, _ := os.Stat(archive); runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		t.Errorf("archive is %v, want private", info.Mode().Perm())
	}
	f, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(zr)
	contents := map[string]string{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(tr)
		contents[h.Name] = string(body)
	}
	if contents["receipts/t1/kept.jpg"] != "jpeg kept.jpg" || contents["receipts/t1/scanning.jpg"] != "jpeg scanning.jpg" {
		t.Fatalf("archive holds %v", contents)
	}
	if _, ok := contents["receipts/t1/orphan.jpg"]; ok {
		t.Fatal("the swept orphan was archived")
	}
	if !strings.Contains(out.String(), archive+" — ") || !strings.Contains(out.String(), " MiB of photos") {
		t.Errorf("log: %q", out)
	}
}

func TestBackupRotatesOnlyAfterAGoodSnapshot(t *testing.T) {
	in := newInstall(t)
	in.photo(t, "t1", "kept.jpg", time.Hour)
	dest := filepath.Join(in.dir, "backups")
	if err := os.MkdirAll(dest, 0o700); err != nil {
		t.Fatal(err)
	}
	older := []string{
		"tabup-2026-11-01T00-00-00.db.gz", "tabup-2026-11-02T00-00-00.db.gz", "tabup-2026-11-03T00-00-00.db.gz",
		"receipts-2026-11-01T00-00-00.tar.gz", "receipts-2026-11-02T00-00-00.tar.gz", "receipts-2026-11-03T00-00-00.tar.gz",
		"notes.txt",
	}
	for _, name := range older {
		if err := os.WriteFile(filepath.Join(dest, name), []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	b, out, _ := in.backup(dest)
	b.Keep = 2
	b.Now = func() time.Time { return time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC) }
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := "notes.txt,receipts-2026-11-03T00-00-00.tar.gz,receipts-2026-12-02T00-00-00.tar.gz," +
		"tabup-2026-11-03T00-00-00.db.gz,tabup-2026-12-02T00-00-00.db.gz"
	if got := strings.Join(names(t, dest), ","); got != want {
		t.Fatalf("after rotation:\n got %s\nwant %s", got, want)
	}
	if !strings.Contains(out.String(), "removed 2 snapshots beyond the last 2") {
		t.Errorf("log: %q", out)
	}
}

// A corrupt database must never cost the good snapshots: the run fails before
// rotation and leaves nothing of its own behind.
func TestBackupRefusesACorruptSnapshotAndKeepsTheOldOnes(t *testing.T) {
	in := newInstall(t)
	// Enough rows for the table to span pages, then a checkpoint so they are
	// in the main file, then the server goes away.
	for i := 0; i < 400; i++ {
		in.exec(t, `INSERT INTO trips (id, name, currency, created_at, updated_at) VALUES (?, ?, 'EUR', 1, 1)`,
			db.NewID(), strings.Repeat("x", 200))
	}
	in.exec(t, `PRAGMA wal_checkpoint(TRUNCATE)`)
	in.sqlDB.Close()

	// Wreck the b-tree page header of the last page, a leaf of trips.
	raw, err := os.ReadFile(in.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	pageSize := int(raw[16])<<8 | int(raw[17])
	if pageSize == 1 {
		pageSize = 65536
	}
	last := len(raw) - pageSize
	for i := 0; i < 12; i++ {
		raw[last+i] = 0xff
	}
	if err := os.WriteFile(in.dbPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(in.dir, "backups")
	if err := os.MkdirAll(dest, 0o700); err != nil {
		t.Fatal(err)
	}
	good := []string{"tabup-2026-11-01T00-00-00.db.gz", "tabup-2026-11-02T00-00-00.db.gz"}
	for _, name := range good {
		if err := os.WriteFile(filepath.Join(dest, name), []byte("good"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	b, _, _ := in.backup(dest)
	b.Keep = 1
	err = b.Run(context.Background())
	if err == nil || !strings.HasPrefix(err.Error(), "Integrity check failed: ") {
		t.Fatalf("want an integrity failure, got %v", err)
	}
	if got := strings.Join(names(t, dest), ","); got != strings.Join(good, ",") {
		t.Fatalf("destination after a failed run: %s", got)
	}
}

func TestBackupWithoutADatabase(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "data", "tabup.db")
	b := &Backup{DBPath: missing, DestDir: filepath.Join(dir, "backups"), Out: io.Discard, Err: io.Discard}
	err := b.Run(context.Background())
	if err == nil || err.Error() != "No database at "+missing {
		t.Fatalf("got %v", err)
	}
	if exists(filepath.Join(dir, "data")) || exists(filepath.Join(dir, "backups")) {
		t.Fatal("a missing database must not create anything")
	}
}

func TestBackupOffsiteCopy(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as rsync")
	}
	in := newInstall(t)
	in.exec(t, "UPDATE expenses SET receipt = NULL") // No stored photos in this installation.
	dest := filepath.Join(in.dir, "backups")
	argsFile := filepath.Join(in.dir, "rsync-args")

	fake := func(exit int) string {
		path := filepath.Join(in.dir, "rsync-"+string(rune('0'+exit)))
		script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > '" + argsFile + "'\necho 'link down' >&2\nexit " + string(rune('0'+exit)) + "\n"
		if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		return path
	}

	b, out, _ := in.backup(dest)
	b.Remote = "backup@vault:/srv/tabup"
	b.rsync = fake(0)
	b.Now = func() time.Time { return time.Date(2026, 12, 2, 1, 0, 0, 0, time.UTC) }
	if err := b.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	want := "-a\n--timeout=60\n--\n" + filepath.Join(dest, "tabup-2026-12-02T01-00-00.db.gz") + "\nbackup@vault:/srv/tabup\n"
	if string(args) != want {
		t.Fatalf("rsync got %q, want %q", args, want)
	}
	if !strings.Contains(out.String(), "copied to backup@vault:/srv/tabup") {
		t.Errorf("log: %q", out)
	}

	// A failed copy is reported and the run still succeeds: the local
	// snapshot is taken and verified.
	b, _, errOut := in.backup(dest)
	b.Remote = "backup@vault:/srv/tabup"
	b.rsync = fake(1)
	b.Now = func() time.Time { return time.Date(2026, 12, 2, 2, 0, 0, 0, time.UTC) }
	if err := b.Run(context.Background()); err != nil {
		t.Fatalf("a failed offsite copy failed the run: %v", err)
	}
	if !strings.Contains(errOut.String(), "Offsite copy failed: ") || !strings.Contains(errOut.String(), "link down") {
		t.Errorf("stderr: %q", errOut)
	}
	if !exists(filepath.Join(dest, "tabup-2026-12-02T02-00-00.db.gz")) {
		t.Error("the local snapshot was lost with the offsite copy")
	}
}

func TestBackupFromEnv(t *testing.T) {
	env := func(vars map[string]string) func(string) (string, bool) {
		return func(name string) (string, bool) { v, ok := vars[name]; return v, ok }
	}
	b, err := BackupFromEnv(nil, env(map[string]string{
		"TABUP_DB": "/srv/tabup/tabup.db", "TABUP_DATA_DIR": "/srv/tabup", "HOME": "/home/op",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if b.DBPath != "/srv/tabup/tabup.db" || b.ReceiptsDir != "/srv/tabup/receipts" ||
		b.DestDir != filepath.Join("/home/op", "backups", "tabup") || b.Keep != 14 || b.Remote != "" {
		t.Fatalf("defaults: %+v", b)
	}

	b, err = BackupFromEnv(nil, env(map[string]string{"TABUP_BACKUP_DIR": "/var/backups/tabup",
		"TABUP_BACKUP_KEEP": "3", "TABUP_BACKUP_REMOTE": "  user@host:/path  "}))
	if err != nil {
		t.Fatal(err)
	}
	if b.DestDir != "/var/backups/tabup" || b.Keep != 3 || b.Remote != "user@host:/path" {
		t.Fatalf("from the environment: %+v", b)
	}

	// The argument wins over the environment, as process.argv[2] did.
	b, err = BackupFromEnv([]string{"/mnt/usb"}, env(map[string]string{"TABUP_BACKUP_DIR": "/var/backups/tabup"}))
	if err != nil || b.DestDir != "/mnt/usb" {
		t.Fatalf("argument: %+v %v", b, err)
	}
	if _, err := BackupFromEnv([]string{"/a", "/b"}, env(nil)); err == nil {
		t.Fatal("two destinations accepted")
	}

	for raw, want := range map[string]int{"": 14, "14": 14, "1": 1, "2.9": 2, " 5 ": 5, "0": 0, "-3": 0, "0.5": 0, "many": 0} {
		if got := keepFrom(raw); got != want {
			t.Errorf("keepFrom(%q) = %d, want %d", raw, got, want)
		}
	}
}

func TestBackupIncompleteReceiptsNeverRotate(t *testing.T) {
	for _, mode := range []string{"absent", "replaced", "empty"} {
		t.Run(mode, func(t *testing.T) {
			in := newInstall(t)
			dest := filepath.Join(in.dir, "backups")
			b, _, _ := in.backup(dest)
			b.Keep = 1
			now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
			b.Now = func() time.Time { return now }
			photo := in.photo(t, "t1", "kept.jpg", time.Hour)
			if err := b.Run(t.Context()); err != nil {
				t.Fatal(err)
			}
			good := strings.Join(names(t, dest), ",")
			now = now.Add(time.Hour)
			switch mode {
			case "absent":
				if err := os.RemoveAll(in.receipts); err != nil {
					t.Fatal(err)
				}
			case "replaced":
				if err := os.Rename(photo, filepath.Join(filepath.Dir(photo), "other.jpg")); err != nil {
					t.Fatal(err)
				}
			case "empty":
				if err := os.Truncate(photo, 0); err != nil {
					t.Fatal(err)
				}
			}
			if err := b.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "receipt") {
				t.Fatalf("incomplete run: %v", err)
			}
			if got := strings.Join(names(t, dest), ","); got != good {
				t.Fatalf("expected %s, got %s", good, got)
			}
		})
	}
}

func TestArchivedPhotosUseSnapshotReferences(t *testing.T) {
	in := newInstall(t)
	photo := in.photo(t, "t1", "kept.jpg", 48*time.Hour)
	refs, err := receiptReferences(t.Context(), in.sqlDB)
	if err != nil {
		t.Fatal(err)
	}
	in.exec(t, "DELETE FROM expenses WHERE id='e1'")
	if n, err := sweepOrphans(t.Context(), in.sqlDB, in.receipts, time.Now().Add(-24*time.Hour), refs); err != nil || n != 0 {
		t.Fatalf("sweep %d: %v", n, err)
	}
	if err := os.Remove(photo); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(in.dir, "receipts.tar.gz")
	if _, err := archiveDir(in.receipts, archive, refs); err == nil || exists(archive) || exists(archive+".partial") {
		t.Fatal("incomplete archive published")
	}
}

func TestRotationKeepsReceiptsPairedWithRetainedSnapshots(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{
		"tabup-2026-12-01T00-00-00.db.gz", "receipts-2026-12-01T00-00-00.tar.gz",
		"receipts-2026-12-02T00-00-00.tar.gz", // interrupted before DB publication
		"tabup-2026-12-03T00-00-00.db.gz", "receipts-2026-12-03T00-00-00.tar.gz",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := (&Backup{Keep: 2}).rotate(dir); err != nil {
		t.Fatal(err)
	}
	if !exists(filepath.Join(dir, "receipts-2026-12-01T00-00-00.tar.gz")) {
		t.Fatal("extra archive evicted receipts belonging to a retained snapshot")
	}
}

// The sweep happens after the SQLite snapshot and before the TAR. Its first
// log record provides a deterministic point to commit a concurrent edit.
type editAfterSweep func()

func (edit editAfterSweep) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte(" orphaned ")) {
		edit()
	}
	return len(p), nil
}

func TestBackupPhotoRoundTripAfterConcurrentEdit(t *testing.T) {
	for _, action := range []string{"delete", "replace"} {
		t.Run(action, func(t *testing.T) {
			in := newInstall(t)
			const trip = "0123456789abcdef"
			in.exec(t, "UPDATE expenses SET receipt=NULL")
			in.exec(t, "INSERT INTO trips(id,name,currency,created_at,updated_at) VALUES(?, 'Porto','EUR',1,1)", trip)
			in.exec(t, "INSERT INTO members(id,trip_id,name) VALUES('m3',?,'Ana')", trip)
			store := receipts.New(receipts.Options{Dir: in.receipts})
			save := func(input string) *receipts.Stored {
				data, err := os.ReadFile(filepath.Join("..", "receipts", "testdata", input))
				if err != nil {
					t.Fatal(err)
				}
				photo, err := store.Save(t.Context(), trip, data)
				if err != nil {
					t.Fatal(err)
				}
				return photo
			}
			old := save("red-corner-lossless.webp")
			in.exec(t, "INSERT INTO expenses(id,trip_id,description,amount,currency,amount_base,paid_by,date,receipt) VALUES('e3',?,'Dinner',7,'EUR',7,'m3',1,?)", trip, old.Filename)
			dest := filepath.Join(in.dir, "backups")
			b, _, _ := in.backup(dest)
			now := time.Now()
			b.Now = func() time.Time { return now }
			b.Keep = 1
			if err := b.Run(t.Context()); err != nil {
				t.Fatal(err)
			}
			pair := names(t, dest)
			if len(pair) != 2 {
				t.Fatalf("expected a pair: %v", pair)
			}
			in.photo(t, trip, "orphan.jpg", 2*orphanAge)
			now = now.Add(time.Minute)
			edited := false
			b.Out = editAfterSweep(func() {
				if action == "delete" {
					in.exec(t, "DELETE FROM expenses WHERE id='e3'")
				} else {
					current := save("red-corner-o6.webp")
					in.exec(t, "UPDATE expenses SET receipt=? WHERE id='e3'", current.Filename)
				}
				if err := store.Delete(t.Context(), trip, old.Filename); err != nil {
					t.Fatal(err)
				}
				edited = true
			})
			if err := b.Run(t.Context()); !edited || err == nil || !strings.Contains(err.Error(), "receipt") {
				t.Fatalf("incomplete snapshot after %s, edit=%t, err=%v", action, edited, err)
			}
			if got := names(t, dest); strings.Join(got, ",") != strings.Join(pair, ",") {
				t.Fatalf("lost the complete snapshot: %v", got)
			}
			// Open the actual retained pair using the reference from the restored DB.
			read := func(name string) []byte {
				file, err := os.Open(filepath.Join(dest, name))
				if err != nil {
					t.Fatal(err)
				}
				defer file.Close()
				r, err := gzip.NewReader(file)
				if err != nil {
					t.Fatal(err)
				}
				defer r.Close()
				data, err := io.ReadAll(r)
				if err != nil {
					t.Fatal(err)
				}
				return data
			}
			path := filepath.Join(in.dir, "restored.db")
			if err := os.WriteFile(path, read(pair[1]), 0600); err != nil {
				t.Fatal(err)
			}
			frozen, err := openReadOnly(path)
			if err != nil {
				t.Fatal(err)
			}
			defer frozen.Close()
			refs, err := receiptReferences(t.Context(), frozen)
			if err != nil || len(refs) != 1 || !refs[trip+"/"+old.Filename] {
				t.Fatalf("restored receipts: %v %v", refs, err)
			}
			tr := tar.NewReader(bytes.NewReader(read(pair[0])))
			for {
				h, err := tr.Next()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				key := strings.TrimPrefix(h.Name, "receipts/")
				if !refs[key] {
					continue
				}
				data, err := io.ReadAll(tr)
				if err != nil || !bytes.Equal(data, old.Sanitised) {
					t.Fatal("changed JPEG")
				}
				if _, err := jpeg.Decode(bytes.NewReader(data)); err != nil {
					t.Fatal(err)
				}
				delete(refs, key)
			}
			if len(refs) > 0 {
				t.Fatal("JPEG missing from retained pair")
			}
		})
	}
}
