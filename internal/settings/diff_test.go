package settings

import (
	"strings"
	"testing"

	// Lets `go test ./... -update` pass the flag to every package.
	_ "github.com/aptnrg007/AgentPulse/internal/golden"
)

func TestUnifiedDiff(t *testing.T) {
	numbered := func(lines ...string) []byte { return []byte(strings.Join(lines, "\n") + "\n") }
	for _, tt := range []struct {
		name          string
		before, after []byte
		want          string
	}{
		{"same", []byte("a\n"), []byte("a\n"), ""},
		{"new file", nil, []byte("a\n"), "--- f\n+++ f\n@@ -0,0 +1,1 @@\n+a\n"},
		{"one line", []byte("{}"), []byte("{\n}\n"),
			"--- f\n+++ f\n@@ -1,1 +1,2 @@\n-{}\n\\ No newline at end of file\n+{\n+}\n"},
		{"two hunks", numbered("1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12"),
			numbered("1", "x", "3", "4", "5", "6", "7", "8", "9", "10", "11", "y"),
			"--- f\n+++ f\n@@ -1,5 +1,5 @@\n 1\n-2\n+x\n 3\n 4\n 5\n@@ -9,4 +9,4 @@\n 9\n 10\n 11\n-12\n+y\n"},
	} {
		if got := UnifiedDiff("f", tt.before, tt.after); got != tt.want {
			t.Errorf("%s:\n got %q\nwant %q", tt.name, got, tt.want)
		}
	}
}
