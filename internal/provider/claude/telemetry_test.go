package claude

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
)

const endpoint = DefaultLogsEndpoint

func envOf(t *testing.T, path string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var s struct{ Env map[string]string }
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatalf("%v\n%s", err, data)
	}
	return s.Env
}

func TestUsageInstallRoundTrip(t *testing.T) {
	for _, name := range []string{"missing", "empty", "user_hooks", "unusual_order", "minified", "crlf"} {
		t.Run(name, func(t *testing.T) {
			path, original := settingsFile(t, name)
			c, err := PlanInstall(path, binary, endpoint)
			apply(t, c, err)
			assertInstalled(t, path)
			env := envOf(t, path)
			if env["OTEL_EXPORTER_OTLP_LOGS_ENDPOINT"] != endpoint || env["CLAUDE_CODE_ENABLE_TELEMETRY"] != "1" ||
				env["OTEL_EXPORTER_OTLP_ENDPOINT"] != "" {
				t.Errorf("env = %v", env)
			}
			if again, err := PlanInstall(path, binary, endpoint); err != nil || !again.Empty() {
				t.Errorf("second install: %v", err)
			}
			// Installing without --usage leaves usage in place.
			if again, err := PlanInstall(path, binary, ""); err != nil || !again.Empty() {
				t.Errorf("install without usage: %v", err)
			}

			c, err = PlanUninstall(path)
			apply(t, c, err)
			after, err := os.ReadFile(path)
			if name == "missing" {
				if !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("created file remains: %s", after)
				}
			} else if err != nil || string(after) != string(original) {
				t.Errorf("not restored:\n got %q\nwant %q", after, original)
			}
			if _, err := os.Stat(path + envSuffix); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("key list remains: %v", err)
			}
		})
	}
}

func TestUsageKeepsTheUsersValues(t *testing.T) {
	path, _ := settingsFile(t, "empty")
	// One value is already as wanted: it stays the user's.
	before := `{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"1","OTEL_METRICS_EXPORTER":"otlp"}}`
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := PlanInstall(path, binary, endpoint)
	apply(t, c, err)
	// A value changed after install is no longer ours to remove.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(string(data), `"2000"`, `"9000"`, 1)
	if err := os.WriteFile(path, []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err = PlanUninstall(path)
	apply(t, c, err)
	got := envOf(t, path)
	want := map[string]string{"CLAUDE_CODE_ENABLE_TELEMETRY": "1", "OTEL_METRICS_EXPORTER": "otlp",
		"OTEL_LOGS_EXPORT_INTERVAL": "9000"}
	if len(got) != len(want) {
		t.Fatalf("env = %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

func TestUsageRefusesToMoveExistingTelemetry(t *testing.T) {
	for name, content := range map[string]string{
		"other endpoint":     `{"env":{"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT":"https://collector.example/v1/logs"}}`,
		"logs via general":   `{"env":{"OTEL_LOGS_EXPORTER":"otlp","OTEL_EXPORTER_OTLP_ENDPOINT":"https://x"}}`,
		"telemetry disabled": `{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"0"}}`,
		"env not an object":  `{"env":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			path, _ := settingsFile(t, "empty")
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := PlanInstall(path, binary, endpoint); err == nil {
				t.Error("accepted")
			}
		})
	}
}
