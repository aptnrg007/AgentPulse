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
		for _, notices := range []bool{true, false} {
			want := Policy{Prompts: mode, Notices: notices}
			if err := Save(home, want); err != nil {
				t.Fatal(err)
			}
			if p, err := Load(home); err != nil || p != want {
				t.Errorf("%+v: %+v %v", want, p, err)
			}
		}
	}
	// Notices alone leaves prompts alone.
	if err := os.WriteFile(Path(home), []byte("notices = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if p, err := Load(home); err != nil || p != (Policy{Prompts: Skip, Notices: true}) {
		t.Errorf("notices only: %+v %v", p, err)
	}
	if err := Save(home, Policy{Prompts: "deny"}); err == nil {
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
		"notices = \"yes\"\n": true, "prompts = \"deny\"\nnotices = true\n": true,
	} {
		home := t.TempDir()
		if err := os.WriteFile(Path(home), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		p, err := Load(home)
		if p != (Policy{Prompts: Skip}) || (err != nil) != wantErr {
			t.Errorf("%q: %+v %v", content, p, err)
		}
	}
}
