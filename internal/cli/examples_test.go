package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/aptnrg007/AgentPulse/internal/config"
	"github.com/aptnrg007/AgentPulse/internal/security"
	"github.com/aptnrg007/AgentPulse/internal/usage"
)

// The shipped examples must load, and say what they claim.
func TestExamples(t *testing.T) {
	home := t.TempDir()
	for from, to := range map[string]string{
		"config.toml": "config.toml", "pricing.json": "pricing.json", "rules/custom.toml": "rules/custom.toml",
	} {
		data, err := os.ReadFile(filepath.Join("../../examples", from))
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(home, to), string(data), 0o600)
	}
	cfg, err := config.Load(home)
	if err != nil || cfg != config.Default() {
		t.Errorf("the example config is not the defaults: %+v %v", cfg, err)
	}
	if table, err := usage.LoadTable(home); err != nil || table["claude-example-model"].Output != 5 {
		t.Errorf("pricing: %v", err)
	}
	engine, err := security.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	for script, want := range map[string]string{
		"docker system prune -af": "custom.docker_prune", "kubectl delete pod x": "cmd.kubectl_delete",
	} {
		hits := engine.MatchScript(script)
		if len(hits) != 1 || hits[0].Rule.ID != want {
			t.Errorf("%s: %+v", script, hits)
		}
	}
	if !engine.Sensitive("infra/prod.tfstate", "/w", "/home/u") {
		t.Error("state file not sensitive")
	}
}
