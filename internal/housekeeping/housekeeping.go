// Package housekeeping is src/lib/housekeeping.ts: what piles up if nobody
// sweeps. Expired sessions, invitations and reset links, and receipt photos
// that never became part of an expense (somebody photographed a receipt and
// closed the sheet). Once at start-up, then every six hours.
package housekeeping

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"os"
	"path/filepath"
	"time"
)

const (
	// Every is how often a sweep runs.
	Every = 6 * time.Hour
	// orphanAfter is how long an unattached photo is left alone: the gap
	// between uploading it and saving the expense can be long (the form sits
	// open while the bill is argued over). Anything an expense points at is
	// never touched, whatever its age.
	orphanAfter = 6 * time.Hour
)

// Sweeper runs the sweeps.
type Sweeper struct {
	DB *sql.DB
	// ReceiptsDir is where receipt photos live.
	ReceiptsDir string
	// Logger prints what a sweep removed (console.log in Node).
	Logger *log.Logger
	// LogError records a failed sweep for the admin (logError("housekeeping")).
	LogError func(ctx context.Context, context string, failure any)
	// Now defaults to time.Now.
	Now func() time.Time
}

// Sweep is sweep(): one pass that never fails the caller.
func (s *Sweeper) Sweep(ctx context.Context) {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	rows, err := s.sweepExpired(ctx, now())
	var photos int
	if err == nil {
		photos, err = s.sweepReceipts(ctx, now())
	}
	if err != nil {
		if s.LogError != nil && !errors.Is(err, context.Canceled) {
			s.LogError(ctx, "housekeeping", err)
		}
		return
	}
	if (rows != 0 || photos != 0) && s.Logger != nil {
		s.Logger.Printf("[housekeeping] %d expired row(s), %d orphaned photo(s)", rows, photos)
	}
}

// Run sweeps at once and then every six hours until ctx is cancelled.
func (s *Sweeper) Run(ctx context.Context) {
	s.Sweep(ctx)
	ticker := time.NewTicker(Every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.Sweep(ctx)
		}
	}
}

// sweepExpired is sweepExpired(): everything with an expiry that has passed.
func (s *Sweeper) sweepExpired(ctx context.Context, now time.Time) (int64, error) {
	ms := now.UnixMilli()
	var total int64
	for _, table := range []string{"sessions", "invites", "password_resets"} {
		res, err := s.DB.ExecContext(ctx, `DELETE FROM `+table+` WHERE expires_at < ?`, ms)
		if err != nil {
			return total, err
		}
		n, _ := res.RowsAffected()
		total += n
	}
	return total, nil
}

// sweepReceipts is sweepReceipts(): photos on disk that no expense points
// at, older than six hours, and the empty folders they leave behind (a
// deleted trip leaves its folder too).
func (s *Sweeper) sweepReceipts(ctx context.Context, now time.Time) (int, error) {
	if s.ReceiptsDir == "" {
		return 0, nil
	}
	if _, err := os.Stat(s.ReceiptsDir); errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}

	referenced := map[string]bool{}
	rows, err := s.DB.QueryContext(ctx, `SELECT trip_id, receipt FROM expenses`)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var trip string
		var receipt sql.NullString
		if err := rows.Scan(&trip, &receipt); err != nil {
			rows.Close()
			return 0, err
		}
		if receipt.Valid && receipt.String != "" {
			referenced[trip+"/"+receipt.String] = true
		}
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}

	cutoff := now.Add(-orphanAfter)
	removed := 0
	tripDirs, err := os.ReadDir(s.ReceiptsDir)
	if err != nil {
		return 0, err
	}
	for _, tripDir := range tripDirs {
		dir := filepath.Join(s.ReceiptsDir, tripDir.Name())
		info, err := os.Stat(dir)
		if err != nil {
			return removed, err
		}
		if !info.IsDir() {
			continue
		}
		files, err := os.ReadDir(dir)
		if err != nil {
			return removed, err
		}
		for _, f := range files {
			if referenced[tripDir.Name()+"/"+f.Name()] {
				continue
			}
			path := filepath.Join(dir, f.Name())
			fi, err := os.Stat(path)
			if err != nil {
				return removed, err
			}
			// Only files: unlink() on a directory failed in Node too.
			if fi.IsDir() || !fi.ModTime().Before(cutoff) {
				continue
			}
			if err := os.Remove(path); err != nil {
				return removed, err
			}
			removed++
		}
		if left, err := os.ReadDir(dir); err == nil && len(left) == 0 {
			_ = os.Remove(dir)
		}
	}
	return removed, nil
}
