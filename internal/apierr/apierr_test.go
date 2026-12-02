package apierr

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The table must be ERROR_TEXT, entry for entry. Checked against the
// TypeScript while it still exists; once the Node server is retired the test
// skips and the table here is the only one.
func TestMatchesTypeScriptTable(t *testing.T) {
	src, err := os.ReadFile("../../src/lib/api-error.ts")
	if os.IsNotExist(err) {
		t.Skip("src/lib/api-error.ts is gone")
	}
	if err != nil {
		t.Fatal(err)
	}
	body := string(src)
	start := strings.Index(body, "export const ERROR_TEXT = {")
	end := strings.Index(body, "} as const;")
	if start < 0 || end < start {
		t.Fatal("ERROR_TEXT not found")
	}
	entry := regexp.MustCompile(`(?m)^\s+([a-z_]+): "((?:[^"\\]|\\.)*)",?$`)
	ts := map[Code]string{}
	for _, m := range entry.FindAllStringSubmatch(body[start:end], -1) {
		ts[Code(m[1])] = m[2]
	}
	if len(ts) == 0 {
		t.Fatal("no entries parsed")
	}
	for c, want := range ts {
		if got, ok := text[c]; !ok {
			t.Errorf("missing code %q", c)
		} else if got != want {
			t.Errorf("%s: %q, TypeScript has %q", c, got, want)
		}
	}
	for c := range text {
		if _, ok := ts[c]; !ok {
			t.Errorf("code %q is not in the TypeScript table", c)
		}
	}
}
