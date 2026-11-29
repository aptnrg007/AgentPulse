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
