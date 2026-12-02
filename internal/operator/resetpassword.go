package operator

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/Ulzuhan/tabup/internal/auth"
	"github.com/Ulzuhan/tabup/internal/db"
	"github.com/Ulzuhan/tabup/internal/jsstr"
)

// ResetPassword sets a new password for an account from the machine that
// holds the database, the port of scripts/reset-password.mjs:
//
//	tabup reset-password --list
//	tabup reset-password ana@example.com
//	tabup reset-password ana@example.com "a password I chose"
//
// There is no reset-by-email flow; the admin panel's recovery link is the
// procedure, and this is the fallback that needs no admin: without it,
// forgetting the only admin's password would lose the trips behind it. It
// requires shell access to the server, which is the point: it is not a route,
// so it cannot be reached from the internet.
//
// The hash is internal/auth's, so the server reads it as one of its own. A
// password chosen on the command line is never written back; a generated one
// is printed once, because somebody has to type it.
type ResetPassword struct {
	DBPath string
	Out    io.Writer
}

const resetUsage = "Usage: tabup reset-password <email> [new-password]"

// fromProvider is an account created through the identity provider. Its hash
// is `oidc$<random>`, a filler no check accepts, and while a provider is
// configured local sign-in answers 404 anyway: giving it a password breaks
// nothing and achieves nothing. It is read from the data, not from the
// environment, because whoever runs this need not have the service's
// variables at hand.
func fromProvider(hash string) bool { return strings.HasPrefix(hash, "oidc$") }

// Run does what the arguments ask; a returned error is the message for the
// operator (stderr, exit 1).
func (r *ResetPassword) Run(ctx context.Context, args []string) error {
	if _, err := os.Stat(r.DBPath); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("No database at %s. Set TABUP_DB or run from the project root.", r.DBPath)
		}
		return err
	}
	sqlDB, err := db.Open(r.DBPath)
	if err != nil {
		return err
	}
	defer sqlDB.Close()

	target := ""
	if len(args) > 0 {
		target = args[0]
	}
	if target == "" || target == "--list" {
		if err := r.list(ctx, sqlDB); err != nil {
			return err
		}
		if target == "" {
			fmt.Fprintln(r.Out, "\n"+resetUsage)
		}
		return nil
	}

	email := auth.NormalizeEmail(target)
	var id, storedEmail, name, hash string
	err = sqlDB.QueryRowContext(ctx, "SELECT id, email, name, password_hash FROM users WHERE email = ?", email).
		Scan(&id, &storedEmail, &name, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("No account with email %s. Run with --list to see them all.", email)
	}
	if err != nil {
		return err
	}
	if fromProvider(hash) {
		return fmt.Errorf("%s signs in through the identity provider; there is no password here to set.\n"+
			"Reset it there instead — while a provider is configured, local sign-in answers 404.", email)
	}

	chosen := len(args) > 1
	password := ""
	if chosen {
		password = args[1]
	} else if password, err = generatePassword(); err != nil {
		return err
	}
	if jsstr.Len(password) < 8 {
		return errors.New("Password must be at least 8 characters.")
	}

	accounts := auth.New(sqlDB, auth.Options{})
	newHash, err := accounts.HashPassword(ctx, password)
	if err != nil {
		return err
	}

	// The password change and the session wipe travel together: whoever was
	// signed in with the old password should not stay signed in after it is
	// replaced.
	var signedOut int64
	err = db.InTx(ctx, sqlDB, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE users SET password_hash = ? WHERE id = ?", newHash, id); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ?", id)
		if err != nil {
			return err
		}
		signedOut, err = res.RowsAffected()
		return err
	})
	if err != nil {
		return err
	}

	fmt.Fprintf(r.Out, "\nPassword updated for %s <%s>.\n", name, storedEmail)
	if !chosen {
		fmt.Fprintf(r.Out, "\n  %s\n\n", password)
		fmt.Fprintln(r.Out, "Written above only — it is not stored anywhere in readable form.")
	}
	fmt.Fprintf(r.Out, "%d active %s signed out.\n", signedOut, plural(signedOut, "session"))

	// Proves the stored hash verifies, with the server's own check, rather
	// than trusting that the format matches what the server expects.
	var stored string
	if err := sqlDB.QueryRowContext(ctx, "SELECT password_hash FROM users WHERE id = ?", id).Scan(&stored); err != nil {
		return err
	}
	if !accounts.VerifyPassword(ctx, password, stored) {
		return errors.New("The stored hash does not verify. The account may now be unreachable.")
	}
	fmt.Fprintln(r.Out, "Verified.")
	return nil
}

// list prints every account, oldest first, marking the ones that belong to
// the identity provider.
func (r *ResetPassword) list(ctx context.Context, sqlDB *sql.DB) error {
	rows, err := sqlDB.QueryContext(ctx, "SELECT email, name, created_at, password_hash FROM users ORDER BY created_at")
	if err != nil {
		return err
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var email, name, hash string
		var created int64
		if err := rows.Scan(&email, &name, &created, &hash); err != nil {
			return err
		}
		mark := ""
		if fromProvider(hash) {
			mark = "  [identity provider]"
		}
		// email.padEnd(32): JavaScript counts UTF-16 units.
		padded := email + strings.Repeat(" ", max(0, 32-jsstr.Len(email)))
		lines = append(lines, fmt.Sprintf("  %s %s  (since %s)%s",
			padded, name, time.UnixMilli(created).UTC().Format("2006-01-02"), mark))
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(lines) == 0 {
		fmt.Fprintln(r.Out, "No accounts yet.")
		return nil
	}
	fmt.Fprintf(r.Out, "%d %s:\n\n", len(lines), plural(int64(len(lines)), "account"))
	for _, line := range lines {
		fmt.Fprintln(r.Out, line)
	}
	return nil
}

// passwordAlphabet leaves out what is read wrong out loud or over a chat —
// no l/1/I, no O/0 — because a generated password gets typed by hand from
// another device.
const passwordAlphabet = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// generatePassword is 20 characters from passwordAlphabet. Bytes at or above
// the largest multiple of the alphabet's length are drawn again, so every
// character is equally likely (the script's plain modulo was not quite).
func generatePassword() (string, error) {
	n := len(passwordAlphabet)
	limit := 256 - 256%n
	out := make([]byte, 0, 20)
	buf := make([]byte, 32)
	for len(out) < 20 {
		if _, err := rand.Read(buf); err != nil {
			return "", err
		}
		for _, b := range buf {
			if int(b) < limit && len(out) < 20 {
				out = append(out, passwordAlphabet[int(b)%n])
			}
		}
	}
	return string(out), nil
}
