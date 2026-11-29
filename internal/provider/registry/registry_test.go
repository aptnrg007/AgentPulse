package registry

import (
	"testing"

	"github.com/aptnrg007/AgentPulse/internal/golden"
	"github.com/aptnrg007/AgentPulse/internal/provider"
)

var _ = golden.Assert // lets `go test ./... -update` pass the flag here

// Every provider declares every capability, and says what is missing.
func TestProvidersDeclareEveryCapability(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range All() {
		for _, key := range []string{"id " + p.ID(), "command " + p.Command()} {
			if seen[key] {
				t.Errorf("%s is used twice", key)
			}
			seen[key] = true
		}
		if got, ok := ByCommand(p.Command()); !ok || got.ID() != p.ID() {
			t.Errorf("ByCommand(%q) = %v %v", p.Command(), got, ok)
		}
		declared := p.Capabilities("")
		if len(declared) != len(provider.CapabilityNames) {
			t.Fatalf("%s declares %d capabilities", p.ID(), len(declared))
		}
		for i, c := range declared {
			if c.Name != provider.CapabilityNames[i] {
				t.Errorf("%s: capability %d is %q", p.ID(), i, c.Name)
			}
			switch c.Support {
			case provider.Yes:
			case provider.Partial, provider.No:
				if c.Note == "" {
					t.Errorf("%s: %s needs a note", p.ID(), c.Name)
				}
			default:
				t.Errorf("%s: %s is %q", p.ID(), c.Name, c.Support)
			}
		}
	}
	if _, ok := ByCommand("nope"); ok {
		t.Error("found a provider that does not exist")
	}
}
