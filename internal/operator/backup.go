package operator

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"modernc.org/sqlite"

	"github.com/Ulzuhan/tabup/internal/config"
	"github.com/Ulzuhan/tabup/internal/jsstr"
)

// Backup takes a consistent snapshot of the database, the port of
// scripts/backup-db.mjs:
//
//	tabup backup-db [destination-directory]
//
// It uses SQLite's backup API rather than copying the file. In WAL mode the
// .db file on its own is not the current state — recent commits live in -wal
// until a checkpoint — so `cp tabup.db` under a running server produces a
// snapshot that is missing writes, or a corrupt one if a checkpoint lands
// mid-copy. The backup API reads through the same locking the server uses, so
// the server keeps serving.
//
// Every snapshot is integrity checked before older ones are rotated out: a
// backup nobody has ever restored is a guess, and rotating on the strength of
// a corrupt file would quietly destroy the good ones.
//
// Environment (as the script): TABUP_DB, TABUP_DATA_DIR (where the server
// keeps the receipt photos), TABUP_BACKUP_DIR (default ~/backups/tabup),
// TABUP_BACKUP_KEEP (default 14) and TABUP_BACKUP_REMOTE (an rsync target).
type Backup struct {
	DBPath string
	// ReceiptsDir is where the server keeps receipt photos. The script looked
	// next to the database; the server writes under TABUP_DATA_DIR. They are
	// the same directory in the image and in deploy/tabup.service, and where
	// they are not, this is the one that has the photos.
	ReceiptsDir string
	DestDir     string
	// Keep is how many snapshots (and photo archives) stay; 0 keeps them all.
	Keep int
	// Remote is an rsync target for an offsite copy; "" for none.
	Remote string

	Now      func() time.Time
	Out, Err io.Writer

	rsync string // the rsync binary; replaced in tests
}

// orphanAge is how old an unattached photo has to be before the backup
// removes it, as in the script. The server's own housekeeping does the same
// after six hours; this is the older, more patient rule.
const orphanAge = 24 * time.Hour

// BackupFromEnv reads the arguments and the environment the way the script
// did: the destination is the first argument, else TABUP_BACKUP_DIR, else
// ~/backups/tabup.
func BackupFromEnv(args []string, lookup config.Lookup) (*Backup, error) {
	if len(args) > 1 {
		return nil, errors.New("usage: tabup backup-db [destination-directory]")
	}
	cfg, err := config.LoadFrom(lookup)
	if err != nil {
		return nil, err
	}
	env := func(name string) string { v, _ := lookup(name); return v }

	dest := ""
	if len(args) == 1 {
		dest = args[0]
	}
	if dest == "" {
		dest = env("TABUP_BACKUP_DIR")
	}
	if dest == "" {
		home := env("HOME")
		if home == "" {
			if home, err = os.UserHomeDir(); err != nil {
				return nil, fmt.Errorf("no destination: pass a directory or set TABUP_BACKUP_DIR (%w)", err)
			}
		}
		dest = filepath.Join(home, "backups", "tabup")
	}

	return &Backup{
		DBPath:      cfg.DBPath,
		ReceiptsDir: cfg.ReceiptsDir,
		DestDir:     dest,
		Keep:        keepFrom(env("TABUP_BACKUP_KEEP")),
		Remote:      strings.TrimSpace(env("TABUP_BACKUP_REMOTE")),
	}, nil
}

// keepFrom is `Number(process.env.TABUP_BACKUP_KEEP || 14)` as the rotation
// used it: unset or empty is 14, a fraction is truncated, and anything below
// one (or not a number) rotates nothing out. The script deleted the oldest
// |n| snapshots for a negative n; keeping them all is the safe reading.
func keepFrom(raw string) int {
	if raw == "" {
		return 14
	}
	n := jsstr.Number(raw)
	if !jsstr.IsFinite(n) || n < 1 {
		return 0
	}
	return int(math.Min(math.Trunc(n), math.MaxInt32))
}

func (b *Backup) now() time.Time {
	if b.Now != nil {
		return b.Now()
	}
	return time.Now()
}

func (b *Backup) log(format string, args ...any) {
	fmt.Fprintf(b.Out, "[%s] %s\n", b.now().UTC().Format("2006-01-02T15:04:05.000Z"), fmt.Sprintf(format, args...))
}

// Run publishes the compressed database only after every referenced photo
// has reached the archive. An incomplete run cannot trigger rotation or rsync.
func (b *Backup) Run(ctx context.Context) error {
	if _, err := os.Stat(b.DBPath); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("No database at %s", b.DBPath)
		}
		return err
	}
	dest, err := filepath.Abs(b.DestDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dest, 0o700); err != nil {
		return err
	}

	started := b.now()
	stamp := started.UTC().Format("2006-01-02T15-04-05")
	snapshot := filepath.Join(dest, "tabup-"+stamp+".db")
	compressed := snapshot + ".gz"
	archive := filepath.Join(dest, "receipts-"+stamp+".tar.gz")

	source, err := openReadOnly(b.DBPath)
	if err != nil {
		return fmt.Errorf("open %s: %w", b.DBPath, err)
	}
	defer source.Close()

	// ── Snapshot ──
	// The file is created here, private and new, before SQLite writes into
	// it: its -wal and -shm take its mode, and an existing file (two runs in
	// the same second) is somebody else's snapshot, not this one's to clobber.
	f, err := os.OpenFile(snapshot, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	f.Close()
	defer removeSnapshot(snapshot)
	for _, output := range []string{compressed, archive} {
		if _, statErr := os.Lstat(output); !errors.Is(statErr, fs.ErrNotExist) {
			if statErr != nil {
				return statErr
			}
			return fmt.Errorf("backup already exists: %s", output)
		}
	}
	if err := copyDatabase(ctx, source, snapshot); err != nil {
		return fmt.Errorf("snapshot: %w", err)
	}

	// ── Verify before touching anything older ──
	integrity, trips, expenses, err := verifySnapshot(ctx, snapshot)
	if err != nil {
		return fmt.Errorf("verify the snapshot: %w", err)
	}
	if integrity != "ok" {
		return fmt.Errorf("Integrity check failed: %s", integrity)
	}

	// Read references from the frozen copy, never from the evolving live DB.
	copyDB, err := openReadOnly(snapshot)
	if err != nil {
		return err
	}
	refs, err := receiptReferences(ctx, copyDB)
	copyDB.Close()
	if err != nil {
		return fmt.Errorf("read snapshot receipts: %w", err)
	}

	// Sweep with live references, retaining any file required by the snapshot.
	if orphans, err := sweepOrphans(ctx, source, b.ReceiptsDir, started.Add(-orphanAge), refs); err != nil {
		fmt.Fprintf(b.Err, "Orphan sweep failed: %v\n", err)
	} else if orphans > 0 {
		b.log("removed %d orphaned %s", orphans, plural(int64(orphans), "photo"))
	}

	// Keep the database name as the commit point. A concurrent edit can
	// remove a photo between the SQLite backup and the directory walk.
	havePhotos := false
	if _, statErr := os.Stat(b.ReceiptsDir); statErr == nil {
		size, err := archiveDir(b.ReceiptsDir, archive, refs)
		if err != nil {
			return fmt.Errorf("receipt archive: %w", err)
		}
		havePhotos = true
		if err := syncBackupDir(dest); err != nil {
			return fmt.Errorf("persist receipt archive: %w", err)
		}
		b.log("%s — %.1f MiB of photos", archive, float64(size)/1024/1024)
	} else if !errors.Is(statErr, fs.ErrNotExist) || len(refs) > 0 {
		return fmt.Errorf("receipt directory for snapshot: %w", statErr)
	}

	size, err := gzipFile(snapshot, compressed)
	if err != nil {
		if havePhotos {
			os.Remove(archive)
		}
		return fmt.Errorf("compress the snapshot: %w", err)
	}
	// The database is now visible. Keep both files even if syncing its
	// directory entry fails, and leave the previous generation untouched.
	if err := syncBackupDir(dest); err != nil {
		return fmt.Errorf("persist snapshot: %w", err)
	}
	b.log("%s — %d trips, %d expenses, %.1f KiB", compressed, trips, expenses, float64(size)/1024)

	// ── Offsite copy, when one is configured ──
	if b.Remote != "" {
		rsync := b.rsync
		if rsync == "" {
			rsync = "rsync"
		}
		out, err := exec.CommandContext(ctx, rsync, "-a", "--timeout=60", "--", compressed, b.Remote).CombinedOutput()
		if err != nil {
			// A failed offsite copy must not fail the run: the local snapshot
			// is already taken and verified, and losing it too would be worse.
			fmt.Fprintf(b.Err, "Offsite copy failed: %v %s\n", err, strings.TrimSpace(string(out)))
		} else {
			b.log("copied to %s", b.Remote)
		}
	}

	// ── Rotate ──
	return b.rotate(dest)
}

// Linux needs the directory synced separately from the file to make a
// rename durable. Other platforms may not support syncing directories.
func syncBackupDir(path string) error {
	if runtime.GOOS != "linux" {
		return nil
	}
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

// copyDatabase is better-sqlite3's db.backup(): the online backup API, all
// pages in one step under one read transaction, so the copy is one instant of
// the database while the server goes on writing.
func copyDatabase(ctx context.Context, source *sql.DB, dst string) error {
	conn, err := source.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	return conn.Raw(func(driverConn any) error {
		backuper, ok := driverConn.(interface {
			NewBackup(string) (*sqlite.Backup, error)
		})
		if !ok {
			return errors.New("the SQLite driver has no backup API")
		}
		backup, err := backuper.NewBackup(fileURI(dst))
		if err != nil {
			return err
		}
		for {
			more, err := backup.Step(-1)
			if err != nil {
				backup.Finish()
				return err
			}
			if !more {
				return backup.Finish()
			}
		}
	})
}

// verifySnapshot opens the copy on its own and asks SQLite whether it is
// sound, and what is in it.
func verifySnapshot(ctx context.Context, path string) (integrity string, trips, expenses int64, err error) {
	copyDB, err := openReadOnly(path)
	if err != nil {
		return "", 0, 0, err
	}
	defer copyDB.Close()

	rows, err := copyDB.QueryContext(ctx, "PRAGMA integrity_check")
	if err != nil {
		return "", 0, 0, err
	}
	var problems []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			rows.Close()
			return "", 0, 0, err
		}
		problems = append(problems, line)
	}
	if err := rows.Close(); err != nil {
		return "", 0, 0, err
	}
	integrity = strings.Join(problems, "; ")
	if integrity != "ok" {
		return integrity, 0, 0, nil
	}
	if err := copyDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM trips").Scan(&trips); err != nil {
		return "", 0, 0, err
	}
	if err := copyDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM expenses").Scan(&expenses); err != nil {
		return "", 0, 0, err
	}
	return integrity, trips, expenses, nil
}

// removeSnapshot deletes the uncompressed copy and the -wal/-shm that opening
// it to verify leaves next to it.
func removeSnapshot(path string) {
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		os.Remove(path + suffix)
	}
}

// gzipFile writes src compressed at level 9 to dst, through a temporary name
// so that an interrupted run never leaves a truncated snapshot that rotation
// would count as a good one.
func gzipFile(src, dst string) (int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	return writeAtomically(dst, func(w io.Writer) error {
		zw, err := gzip.NewWriterLevel(w, gzip.BestCompression)
		if err != nil {
			return err
		}
		if _, err := io.Copy(zw, in); err != nil {
			return err
		}
		return zw.Close()
	})
}

// writeAtomically creates dst (mode 0600) with what write produces, or
// nothing at all.
func writeAtomically(dst string, write func(io.Writer) error) (int64, error) {
	partial := dst + ".partial"
	out, err := os.OpenFile(partial, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	fail := func(err error) (int64, error) {
		out.Close()
		os.Remove(partial)
		return 0, err
	}
	if err := out.Chmod(0o600); err != nil {
		return fail(err)
	}
	if err := write(out); err != nil {
		return fail(err)
	}
	if err := out.Sync(); err != nil {
		return fail(err)
	}
	info, err := out.Stat()
	if err != nil {
		return fail(err)
	}
	if err := out.Close(); err != nil {
		os.Remove(partial)
		return 0, err
	}
	if err := os.Rename(partial, dst); err != nil {
		os.Remove(partial)
		return 0, err
	}
	return info.Size(), nil
}

func receiptReferences(ctx context.Context, source *sql.DB) (map[string]bool, error) {
	rows, err := source.QueryContext(ctx, "SELECT trip_id, receipt FROM expenses WHERE receipt IS NOT NULL AND receipt != ''")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	refs := make(map[string]bool)
	for rows.Next() {
		var trip, photo string
		if err := rows.Scan(&trip, &photo); err != nil {
			return nil, err
		}
		refs[trip+"/"+photo] = true
	}
	return refs, rows.Err()
}

// sweepOrphans removes photos older than cutoff that no expense points at, as
// the script did: only files inside a trip's folder, never the folders.
func sweepOrphans(ctx context.Context, source *sql.DB, root string, cutoff time.Time, snapshot map[string]bool) (int, error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}

	referenced, err := receiptReferences(ctx, source)
	if err != nil {
		return 0, err
	}

	removed := 0
	for _, tripDir := range entries {
		dir := filepath.Join(root, tripDir.Name())
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			continue
		}
		files, err := os.ReadDir(dir)
		if err != nil {
			return removed, err
		}
		for _, file := range files {
			key := tripDir.Name() + "/" + file.Name()
			if referenced[key] || snapshot[key] {
				continue
			}
			path := filepath.Join(dir, file.Name())
			info, err := os.Stat(path)
			if err != nil || info.IsDir() || !info.ModTime().Before(cutoff) {
				continue
			}
			if err := os.Remove(path); err != nil {
				return removed, err
			}
			removed++
		}
	}
	return removed, nil
}

// archiveDir is `tar -czf archive -C <parent> <dir>`: the directory and
// everything under it, named from the directory itself (receipts/...).
func archiveDir(dir, archive string, missing map[string]bool) (int64, error) {
	parent := filepath.Dir(dir)
	return writeAtomically(archive, func(w io.Writer) error {
		zw := gzip.NewWriter(w)
		tw := tar.NewWriter(zw)
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			link := ""
			if info.Mode()&fs.ModeSymlink != 0 {
				if link, err = os.Readlink(path); err != nil {
					return err
				}
			}
			header, err := tar.FileInfoHeader(info, link)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(parent, path)
			if err != nil {
				return err
			}
			header.Name = filepath.ToSlash(rel)
			if info.IsDir() {
				header.Name += "/"
			}
			if err := tw.WriteHeader(header); err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return nil
			}
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			defer f.Close()
			n, err := io.Copy(tw, f)
			if err == nil && n > 0 && n == header.Size {
				key, err := filepath.Rel(dir, path)
				if err != nil {
					return err
				}
				delete(missing, filepath.ToSlash(key))
			}
			return err
		})
		if err != nil {
			return err
		}
		if len(missing) > 0 {
			return fmt.Errorf("%d referenced receipt(s) missing from archive", len(missing))
		}
		if err := tw.Close(); err != nil {
			return err
		}
		return zw.Close()
	})
}

// rotate keeps the newest Keep snapshots and their matching photo archives.
// A crash can leave a TAR without its database. That extra TAR must never
// evict the receipts of a database that we still keep.
// The names sort by time because the stamp is in them.
func (b *Backup) rotate(dest string) error {
	if b.Keep <= 0 {
		return nil
	}
	entries, err := os.ReadDir(dest)
	if err != nil {
		return err
	}
	var snapshots, photos []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		switch {
		case strings.HasPrefix(name, "tabup-") && strings.HasSuffix(name, ".db.gz"):
			snapshots = append(snapshots, name)
		case strings.HasPrefix(name, "receipts-") && strings.HasSuffix(name, ".tar.gz"):
			photos = append(photos, name)
		}
	}
	oldest := func(names []string) []string {
		sort.Strings(names)
		if len(names) <= b.Keep {
			return nil
		}
		return names[:len(names)-b.Keep]
	}
	old, oldPhotos := oldest(snapshots), oldest(photos)
	for _, name := range old {
		if err := os.Remove(filepath.Join(dest, name)); err != nil {
			return err
		}
	}
	for _, name := range oldPhotos {
		stamp := strings.TrimSuffix(strings.TrimPrefix(name, "receipts-"), ".tar.gz")
		db := filepath.Join(dest, "tabup-"+stamp+".db")
		// The temporary SQLite file also protects concurrent snapshots.
		if _, err := os.Stat(db); !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if _, err := os.Stat(db + ".gz"); !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err := os.Remove(filepath.Join(dest, name)); err != nil {
			return err
		}
	}
	if len(old) > 0 {
		b.log("removed %d %s beyond the last %d", len(old), plural(int64(len(old)), "snapshot"), b.Keep)
	}
	return nil
}
