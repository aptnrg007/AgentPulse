package codex

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/aptnrg007/AgentPulse/internal/provider"
)

const binary = "/opt/agent pulse/bin/agentpulse"

func TestInstallKeepsOtherHooks(t *testing.T) {
	for name, original := range map[string]string{
		"missing": "",
		"empty":   "{}\n",
		"user hooks": `{
  "description": "mine",
  "hooks": {
    "Stop": [
      { "hooks": [ { "type": "command", "command": "say done" } ] }
    ],
    "PreToolUse": [
      { "matcher": "Bash", "hooks": [ { "type": "command", "command": "'/x/agentpulse' hook claude" } ] }
    ]
  }
}
`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "hooks.json")
			if original != "" {
				if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			install := func() bool {
				c, err := Adapter{}.PlanInstall(path, provider.InstallOptions{Binary: binary})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := c.Apply(); err != nil {
					t.Fatal(err)
				}
				return !c.Empty()
			}
			if !install() || install() {
				t.Error("install is not idempotent")
			}
			got, err := Adapter{}.Registered(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range hookEvents {
				if !slices.Equal(got[name], []string{binary}) {
					t.Errorf("%s: %v", name, got[name])
				}
			}
			data, err := os.ReadFile(path)
			if err != nil || !json.Valid(data) || !strings.Contains(string(data), `"'/opt/agent pulse/bin/agentpulse' hook codex"`) {
				t.Fatalf("%v: %s", err, data)
			}
			c, err := Adapter{}.PlanUninstall(path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.Apply(); err != nil {
				t.Fatal(err)
			}
			data, err = os.ReadFile(path)
			if original == "" {
				if !os.IsNotExist(err) {
					t.Errorf("the created file remains: %s", data)
				}
			} else if string(data) != original {
				t.Errorf("not restored:\n got %q\nwant %q", data, original)
			}
		})
	}
}

func TestInstallRefusesPathsItCannotQuote(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	for _, bad := range []string{"/it's/agentpulse", "/a\nb/agentpulse", "/x/other-name"} {
		if _, err := (Adapter{}).PlanInstall(path, provider.InstallOptions{Binary: bad}); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestDiagnoseAndVersion(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	old := InstalledVersion
	t.Cleanup(func() { InstalledVersion = old })

	for content, want := range map[string]provider.Level{
		"": provider.Pass, "[features]\nhooks = true\n": provider.Pass,
		"[features]\nhooks = false\n": provider.Fail, "[features]\ncodex_hooks = false\n": provider.Fail,
		"[broken": provider.Warn,
	} {
		if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := (Adapter{}).Diagnose(context.Background()); got[0].Level != want {
			t.Errorf("%q: %+v", content, got)
		}
	}
	for version, want := range map[string]provider.Level{
		TestedVersion: provider.Pass, "0.130.0": provider.Warn, "9.0.0": provider.Warn, "?": provider.Warn,
	} {
		InstalledVersion = func(context.Context) (string, error) { return "codex-cli " + version, nil }
		if got := (Adapter{}).CheckVersion(context.Background()); got.Level != want {
			t.Errorf("%s: %+v", version, got)
		}
	}
}
