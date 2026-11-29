package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aptnrg007/AgentPulse/internal/provider/claude"
	"github.com/aptnrg007/AgentPulse/internal/provider/codex"
)

func execute(t *testing.T, args ...string) string {
	t.Helper()
	cmd := New()
	out := &strings.Builder{}
	cmd.SetOut(out)
	cmd.SetErr(out)
	cmd.SetArgs(args)
	if err := cmd.ExecuteContext(t.Context()); err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
	return out.String()
}

// sandbox points every location install can touch into a temp dir.
func sandbox(t *testing.T) (userFile, projectFile string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", filepath.Join(dir, "home"))
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	// No agent is found on this machine: a test makes the ones it wants.
	t.Setenv("PATH", "")
	t.Setenv("AGENTPULSE_HOME", filepath.Join(dir, "agentpulse"))
	project := filepath.Join(dir, "project")
	if err := os.Mkdir(project, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(project)
	old, oldHost, oldVersion := executable, hostName, claude.InstalledVersion
	t.Cleanup(func() { executable, hostName, claude.InstalledVersion = old, oldHost, oldVersion })
	// Never the real claude or codex command.
	oldCodex := codex.InstalledVersion
	t.Cleanup(func() { codex.InstalledVersion = oldCodex })
	codex.InstalledVersion = func(context.Context) (string, error) { return "codex-cli 0.172.0\n", nil }
	claude.InstalledVersion = func(context.Context) (string, error) { return "2.1.332 (Claude Code)\n", nil }
	hostName = func() (string, error) { return "testhost", nil }
	executable = func() (string, error) { return "/opt/bin/agentpulse", nil }
	return filepath.Join(dir, "home", ".claude", "settings.json"),
		filepath.Join(project, ".claude", "settings.local.json")
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestInstallCommands(t *testing.T) {
	for _, scope := range []string{"user", "project", "config dir"} {
		t.Run(scope, func(t *testing.T) {
			target, projectFile := sandbox(t)
			var flags []string
			switch scope {
			case "project":
				target, flags = projectFile, []string{"--project"}
			case "config dir":
				dir := t.TempDir()
				t.Setenv("CLAUDE_CONFIG_DIR", dir)
				target = filepath.Join(dir, "settings.json")
			}
			args := func(verb string, extra ...string) []string {
				return append(append([]string{verb, "claude"}, flags...), extra...)
			}
			expect := func(out, want string) {
				t.Helper()
				if !strings.Contains(out, want) {
					t.Errorf("output %q lacks %q", out, want)
				}
			}

			database := filepath.Join(os.Getenv("AGENTPULSE_HOME"), "agentpulse.db")
			diff := execute(t, args("install", "--dry-run")...)
			expect(diff, "+++ ")
			expect(diff, `"/opt/bin/agentpulse"`)
			if exists(target) || exists(database) {
				t.Fatal("dry run wrote a file")
			}
			expect(execute(t, args("install")...), "installed in "+target)
			if !exists(target) {
				t.Fatalf("%s was not written", target)
			}
			if !exists(database) {
				t.Error("install did not create the database")
			}
			expect(execute(t, args("install")...), "already installed in")
			expect(execute(t, args("uninstall", "--dry-run")...), "would delete")
			if !exists(target) {
				t.Fatal("dry run deleted the file")
			}
			expect(execute(t, args("uninstall")...), "removed from")
			if exists(target) {
				t.Error("the file install created remains")
			}
			expect(execute(t, args("uninstall")...), "nothing to remove from")
		})
	}
}

func TestInstallUsage(t *testing.T) {
	userFile, _ := sandbox(t)
	write(t, userFile, "{\n  \"model\": \"opus\"\n}\n", 0o600)
	out := execute(t, "install", "claude", "--usage")
	data, err := os.ReadFile(userFile)
	if err != nil || !strings.Contains(string(data), "OTEL_EXPORTER_OTLP_LOGS_ENDPOINT") ||
		!strings.Contains(out, "Restart running Claude Code sessions") {
		t.Fatalf("%v\n%s\n%s", err, data, out)
	}

	cmd := New()
	cmd.SetOut(&strings.Builder{})
	cmd.SetErr(&strings.Builder{})
	cmd.SetArgs([]string{"install", "claude", "--usage", "--project"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "user settings") {
		t.Errorf("--usage --project: %v", err)
	}
}

// One command registers every agent that is there, and sets up its usage.
func TestInstallAll(t *testing.T) {
	userFile, _ := sandbox(t)

	cmd := New()
	out := &strings.Builder{}
	cmd.SetOut(out)
	cmd.SetErr(out)
	cmd.SetArgs([]string{"install"})
	if err := cmd.ExecuteContext(t.Context()); err == nil || !strings.Contains(err.Error(), "no supported agent") {
		t.Fatalf("with no agent: %v\n%s", err, out)
	}
	if exists(userFile) {
		t.Fatal("registered an agent that is not there")
	}

	write(t, userFile, "{\n  \"model\": \"opus\"\n}\n", 0o600) // Claude's directory now exists
	original := "{\n  \"model\": \"opus\"\n}\n"
	read := func() string {
		data, err := os.ReadFile(userFile)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if out := execute(t, "install", "--dry-run"); !strings.Contains(out, "+++ ") || read() != original {
		t.Errorf("dry run: %s", out)
	}
	if out := execute(t, "install"); !strings.Contains(out, "installed in "+userFile) ||
		!strings.Contains(out, "Restart running Claude Code sessions") {
		t.Errorf("install: %s", out)
	}
	if out := execute(t, "install"); !strings.Contains(out, "Prompts: stored, with secrets redacted") {
		t.Errorf("install does not say what happens to prompts: %s", out)
	}
	if got := read(); !strings.Contains(got, `"hooks"`) || !strings.Contains(got, "OTEL_EXPORTER_OTLP_LOGS_ENDPOINT") {
		t.Errorf("settings: %s", got)
	}
	if out := execute(t, "uninstall"); !strings.Contains(out, "removed from "+userFile) || read() != original {
		t.Errorf("uninstall: %s\n%s", out, read())
	}
	if out := execute(t, "install", "--no-usage"); strings.Contains(out, "Restart") || strings.Contains(read(), "OTEL_") {
		t.Errorf("--no-usage: %s\n%s", out, read())
	}
}

// Telemetry the user already sends elsewhere is left alone: only hooks go in.
func TestInstallAllKeepsExistingTelemetry(t *testing.T) {
	userFile, projectFile := sandbox(t)
	write(t, userFile, `{"env":{"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT":"http://collector.example/v1/logs"}}`, 0o600)
	out := execute(t, "install")
	data, err := os.ReadFile(userFile)
	if err != nil || !strings.Contains(out, "usage not set up") || !strings.Contains(string(data), `"hooks"`) ||
		!strings.Contains(string(data), "collector.example") || strings.Contains(string(data), "OTEL_LOGS_EXPORTER") {
		t.Fatalf("%v\n%s\n%s", err, out, data)
	}

	execute(t, "install", "claude", "--project")
	if out := execute(t, "uninstall"); !strings.Contains(out, "still installed in "+projectFile) {
		t.Errorf("uninstall: %s", out)
	}
}

// install and uninstall keep the record of this machine and its hooks.
func TestInstallRecordsTheInventory(t *testing.T) {
	userFile, projectFile := sandbox(t)
	if err := os.MkdirAll(filepath.Dir(userFile), 0o700); err != nil { // Claude Code is here
		t.Fatal(err)
	}
	if out := execute(t, "uninstall"); exists(filepath.Join(os.Getenv("AGENTPULSE_HOME"), "agentpulse.db")) {
		t.Fatalf("uninstall created a database: %s", out)
	}
	execute(t, "install")
	execute(t, "install", "claude", "--project")
	status := execute(t, "status")
	for _, want := range []string{"testhost (", "Claude Code 2.1.332: 15 events in " + userFile, "events in " + projectFile} {
		if !strings.Contains(status, want) {
			t.Errorf("status lacks %q:\n%s", want, status)
		}
	}
	execute(t, "uninstall", "claude", "--project")
	execute(t, "uninstall")
	if status := execute(t, "status"); strings.Contains(status, "Installed ") {
		t.Errorf("still recorded:\n%s", status)
	}
}

// The one command covers Codex too, and says what only the user can do.
func TestInstallAllWithCodex(t *testing.T) {
	userFile, _ := sandbox(t)
	codexDir := filepath.Join(os.Getenv("HOME"), ".codex")
	if err := os.MkdirAll(codexDir, 0o700); err != nil {
		t.Fatal(err)
	}
	hooksFile := filepath.Join(codexDir, "hooks.json")

	out := execute(t, "install")
	if !strings.Contains(out, "Claude Code: not found") || !strings.Contains(out, "installed in "+hooksFile) ||
		!strings.Contains(out, "run /hooks") || exists(userFile) {
		t.Fatalf("install: %s", out)
	}
	if status := execute(t, "status"); !strings.Contains(status, "Codex 0.172.0: 14 events in "+hooksFile) {
		t.Errorf("status: %s", status)
	}
	if out := execute(t, "uninstall"); !strings.Contains(out, "removed from "+hooksFile) || exists(hooksFile) {
		t.Errorf("uninstall: %s", out)
	}
}
