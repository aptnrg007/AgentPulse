package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	t.Setenv("AGENTPULSE_HOME", filepath.Join(dir, "agentpulse"))
	project := filepath.Join(dir, "project")
	if err := os.Mkdir(project, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(project)
	old := executable
	t.Cleanup(func() { executable = old })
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
