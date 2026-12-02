package operator

import (
	"bytes"
	"context"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Ulzuhan/tabup/internal/auth"
)

// "old password" at the cost the Node script wrote (scrypt N=16384, p=1);
// the same hash internal/auth's tests use.
const nodeOldHash = "scrypt$16384$8$1$00112233445566778899aabbccddeeff$439f06436d83e008c05484e53429d6973f6892a2f46b150a4734c183e6d732c95f303b694bd55da8df9576b12709da4e847e6188d16bc843250a047a83cb4af8"

type accounts struct {
	path string
	*install
}

func newAccounts(t *testing.T) *accounts {
	t.Helper()
	in := newInstall(t)
	// Ana: local, two live sessions. Bea: through the provider.
	in.exec(t, `INSERT INTO users (id, email, name, password_hash, created_at, role, approved_at)
		VALUES ('u1', 'ana@example.com', 'Ana', ?, 1764633600000, 'admin', 1),
		       ('u2', 'bea@example.com', 'Bea', 'oidc$0123456789abcdef', 1764720000000, 'user', 1)`, nodeOldHash)
	in.exec(t, `INSERT INTO sessions (token_hash, user_id, created_at, expires_at)
		VALUES ('h1', 'u1', 1, 9999999999999), ('h2', 'u1', 1, 9999999999999), ('h3', 'u2', 1, 9999999999999)`)
	return &accounts{path: in.dbPath, install: in}
}

func (a *accounts) run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := (&ResetPassword{DBPath: a.path, Out: &out}).Run(context.Background(), args)
	return out.String(), err
}

func (a *accounts) hashOf(t *testing.T, id string) string {
	t.Helper()
	var hash string
	if err := a.sqlDB.QueryRow("SELECT password_hash FROM users WHERE id = ?", id).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	return hash
}

func (a *accounts) sessionsOf(t *testing.T, id string) int {
	t.Helper()
	var n int
	if err := a.sqlDB.QueryRow("SELECT COUNT(*) FROM sessions WHERE user_id = ?", id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// verifies is the server's own check, the one a sign-in runs.
func (a *accounts) verifies(t *testing.T, password, hash string) bool {
	t.Helper()
	return auth.New(a.sqlDB, auth.Options{}).VerifyPassword(context.Background(), password, hash)
}

func TestResetPasswordList(t *testing.T) {
	a := newAccounts(t)
	want := "2 accounts:\n\n" +
		"  ana@example.com                  Ana  (since 2025-12-02)\n" +
		"  bea@example.com                  Bea  (since 2025-12-03)  [identity provider]\n"
	out, err := a.run(t, "--list")
	if err != nil || out != want {
		t.Fatalf("--list:\n%q\nwant\n%q (%v)", out, want, err)
	}
	// Without arguments: the same list, then how to use it.
	out, err = a.run(t)
	if err != nil || out != want+"\nUsage: tabup reset-password <email> [new-password]\n" {
		t.Fatalf("no arguments: %q (%v)", out, err)
	}

	empty := newInstall(t)
	var buf bytes.Buffer
	if err := (&ResetPassword{DBPath: empty.dbPath, Out: &buf}).Run(context.Background(), []string{"--list"}); err != nil ||
		buf.String() != "No accounts yet.\n" {
		t.Fatalf("empty: %q (%v)", buf.String(), err)
	}
}

func TestResetPasswordChosen(t *testing.T) {
	a := newAccounts(t)
	out, err := a.run(t, "  ANA@Example.com ", "a password I chose")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := "\nPassword updated for Ana <ana@example.com>.\n2 active sessions signed out.\nVerified.\n"
	if out != want {
		t.Fatalf("output %q, want %q", out, want)
	}
	if strings.Contains(out, "a password I chose") {
		t.Fatal("a chosen password was printed")
	}
	hash := a.hashOf(t, "u1")
	if !strings.HasPrefix(hash, "scrypt$32768$8$3$") || !a.verifies(t, "a password I chose", hash) {
		t.Fatalf("stored hash %q is not the server's format or does not verify", hash)
	}
	if a.verifies(t, "old password", hash) {
		t.Fatal("the old password still works")
	}
	if a.sessionsOf(t, "u1") != 0 || a.sessionsOf(t, "u2") != 1 {
		t.Fatal("sessions: only Ana's must be signed out")
	}
}

func TestResetPasswordGenerated(t *testing.T) {
	a := newAccounts(t)
	out, err := a.run(t, "ana@example.com")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	m := regexp.MustCompile(`^\nPassword updated for Ana <ana@example\.com>\.\n\n  ([a-zA-Z0-9]{20})\n\n` +
		`Written above only — it is not stored anywhere in readable form\.\n2 active sessions signed out\.\nVerified\.\n$`).
		FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("output: %q", out)
	}
	if strings.ContainsAny(m[1], "l1IO0") {
		t.Fatalf("generated %q uses a character that is read wrong", m[1])
	}
	if !a.verifies(t, m[1], a.hashOf(t, "u1")) {
		t.Fatal("the printed password does not open the account")
	}
	// Nothing readable is kept anywhere.
	if strings.Contains(a.hashOf(t, "u1"), m[1]) {
		t.Fatal("the password is in the database")
	}
}

func TestResetPasswordRefusals(t *testing.T) {
	a := newAccounts(t)
	before := a.hashOf(t, "u1")
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"nadie@example.com"}, "No account with email nadie@example.com. Run with --list to see them all."},
		{[]string{"bea@example.com", "a long enough one"}, "bea@example.com signs in through the identity provider; " +
			"there is no password here to set.\nReset it there instead — while a provider is configured, local sign-in answers 404."},
		{[]string{"ana@example.com", "short"}, "Password must be at least 8 characters."},
		// Seven characters but ten bytes: the length is JavaScript's, not len().
		{[]string{"ana@example.com", "ñññ1234"}, "Password must be at least 8 characters."},
		// An empty argument is a chosen password, not a request for one.
		{[]string{"ana@example.com", ""}, "Password must be at least 8 characters."},
	}
	for _, c := range cases {
		out, err := a.run(t, c.args...)
		if err == nil || err.Error() != c.want {
			t.Errorf("%q: error %v, want %q", c.args, err, c.want)
		}
		if out != "" {
			t.Errorf("%q: printed %q", c.args, out)
		}
	}
	if a.hashOf(t, "u1") != before || a.sessionsOf(t, "u1") != 2 || a.hashOf(t, "u2") != "oidc$0123456789abcdef" {
		t.Fatal("a refusal changed an account")
	}
	// Eight characters (eleven bytes) is long enough.
	if _, err := a.run(t, "ana@example.com", "ñññ12345"); err != nil {
		t.Fatalf("eight units refused: %v", err)
	}
}

func TestResetPasswordWithoutADatabase(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "data", "tabup.db")
	err := (&ResetPassword{DBPath: missing, Out: &bytes.Buffer{}}).Run(context.Background(), []string{"--list"})
	if err == nil || err.Error() != "No database at "+missing+". Set TABUP_DB or run from the project root." {
		t.Fatalf("got %v", err)
	}
	if exists(filepath.Dir(missing)) {
		t.Fatal("a missing database must not be created")
	}
}

func TestGeneratedPasswordsAreUniform(t *testing.T) {
	counts := map[rune]int{}
	for i := 0; i < 2000; i++ {
		p, err := generatePassword()
		if err != nil {
			t.Fatal(err)
		}
		if len(p) != 20 {
			t.Fatalf("length %d", len(p))
		}
		for _, r := range p {
			counts[r]++
		}
	}
	if len(counts) != len(passwordAlphabet) {
		t.Fatalf("%d distinct characters, want %d", len(counts), len(passwordAlphabet))
	}
	// 40 000 draws over 57 characters: about 702 each. A plain modulo would
	// favour the first 256 % 57 = 28 characters (about 781 against 625); the
	// two halves' averages differ by a handful when every byte is fair.
	var first, rest float64
	for i, r := range passwordAlphabet {
		if i < 256%len(passwordAlphabet) {
			first += float64(counts[r]) / 28
		} else {
			rest += float64(counts[r]) / 29
		}
	}
	if d := first - rest; d > 40 || d < -40 {
		t.Fatalf("first 28 characters average %.0f, the rest %.0f", first, rest)
	}
}
