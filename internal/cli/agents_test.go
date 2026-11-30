package cli

import (
	"strings"
	"testing"

	"github.com/aptnrg007/AgentPulse/internal/store"
)

// An agent that does not report failures shows none as "-", never as 0.
func TestSessionRowsAcrossAgents(t *testing.T) {
	claude := store.Session{ID: "claude_code:a", Provider: "claude_code"}
	codex := store.Session{ID: "codex:b", Provider: "codex"}
	one := sessionRows([]store.Session{claude})
	if one[0][0] != "STARTED" || one[1][6] != "0" {
		t.Errorf("one agent: %v", one)
	}
	both := sessionRows([]store.Session{claude, codex})
	if both[0][0] != "AGENT" || both[1][7] != "0" || both[2][7] != "-" || both[2][0] != "codex" {
		t.Errorf("two agents: %v", both)
	}
	if got := counts(codex); !strings.Contains(got, "errors not reported") {
		t.Errorf("counts = %q", got)
	}
	for name, want := range map[string]string{"claude": "claude_code", "claude_code": "claude_code", "codex": "codex"} {
		if got, err := providerID(name); err != nil || got != want {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
	if _, err := providerID("nope"); err == nil {
		t.Error("accepted an unknown agent")
	}
}

// Codex IDs start with the time, so sessions started close together need more
// than eight characters to be told apart.
func TestShortID(t *testing.T) {
	for id, want := range map[string]string{
		"codex:01a22d53-772f-7762-8f1f-fa517df4ab1b":       "01a22d53-772f",
		"codex:01a22d53-c699-71d0-85eb-cd434af4843f":       "01a22d53-c699",
		"claude_code:09498356-6270-4fb6-8cb7-b3f007a43faf": "09498356",
		"claude_code:aaaaaaaa-1111-2222-3333-444444444444": "aaaaaaaa",
		"claude_code:s": "s",
	} {
		if got := shortID(id); got != want {
			t.Errorf("shortID(%q) = %q, want %q", id, got, want)
		}
	}
}
