package policy

import (
	"os"
	"testing"

	_ "github.com/aptnrg007/AgentPulse/internal/golden" // for -update
)

func TestLoadAndSave(t *testing.T) {
	home := t.TempDir()
	if p, err := Load(home); err != nil || p.Prompts != Skip {
		t.Fatalf("no file: %+v %v", p, err)
	}
	for _, mode := range Modes {
		if err := Save(home, Policy{mode}); err != nil {
			t.Fatal(err)
		}
		if p, err := Load(home); err != nil || p.Prompts != mode {
			t.Errorf("%s: %+v %v", mode, p, err)
		}
	}
	if err := Save(home, Policy{"deny"}); err == nil {
		t.Error("saved an unknown mode")
	}
	info, err := os.Stat(Path(home))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v %v", info.Mode(), err)
	}
}

// Anything wrong with the file must leave prompts alone.
func TestLoadFailsOpen(t *testing.T) {
	for content, wantErr := range map[string]bool{
		"": false, "# nothing\n": false,
		"prompts = \"Block\"\n": true, "prompts = true\n": true, "prompt = \"block\"\n": true,
		"prompts = \"block\"\nextra = 1\n": true, "prompts = ": true,
	} {
		home := t.TempDir()
		if err := os.WriteFile(Path(home), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		p, err := Load(home)
		if p.Prompts != Skip || (err != nil) != wantErr {
			t.Errorf("%q: %+v %v", content, p, err)
		}
	}
}
