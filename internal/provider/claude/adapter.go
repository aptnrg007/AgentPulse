package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/event"
	"github.com/aptnrg007/AgentPulse/internal/provider"
	"github.com/aptnrg007/AgentPulse/internal/settings"
)

// Adapter is Claude Code as a provider.
type Adapter struct{}

var (
	_ provider.Provider   = Adapter{}
	_ provider.UsageSetup = Adapter{}

	_ provider.PromptEnforcer = Adapter{}
	_ provider.Notifier       = Adapter{}
)

// These are replaced in tests.
var (
	// ManagedSettings is where an administrator's settings would be.
	ManagedSettings = func() string {
		if runtime.GOOS == "darwin" {
			return "/Library/Application Support/ClaudeCode/managed-settings.json"
		}
		return "/etc/claude-code/managed-settings.json"
	}
	// InstalledVersion asks the claude command for its version.
	InstalledVersion = func(ctx context.Context) (string, error) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "claude", "--version").Output()
		if err != nil {
			return "", fmt.Errorf("run claude --version: %w", err)
		}
		return string(out), nil
	}
)

func (Adapter) ID() string       { return Provider }
func (Adapter) Command() string  { return "claude" }
func (Adapter) Name() string     { return "Claude Code" }
func (Adapter) Events() []string { return HookEvents }

func (Adapter) Normalize(payload []byte, receivedAt time.Time) (event.Envelope, error) {
	return Normalize(payload, receivedAt)
}

// Foreign recognises Grok Build, which runs the hooks in Claude's settings by
// default: it names the event in GROK_HOOK_EVENT and in a camel-case field that
// Claude Code never sends. Taken from Grok's documentation, not yet seen here.
func (Adapter) Foreign(payload []byte, getenv func(string) string) bool {
	if getenv("GROK_HOOK_EVENT") != "" {
		return true
	}
	var p map[string]json.RawMessage // exact keys, unlike a struct
	if json.Unmarshal(payload, &p) != nil {
		return false // Normalize says what is wrong with it
	}
	_, found := p["hookEventName"]
	return found
}

func (Adapter) Salvage(head, tail []byte) ([]byte, error) { return Salvage(head, tail) }

// FileInput reads what Write, Edit, MultiEdit and NotebookEdit put in a file.
func (Adapter) FileInput(_ string, input json.RawMessage) (paths, written []string) {
	var in struct {
		Content   string `json:"content"`
		NewString string `json:"new_string"`
		NewSource string `json:"new_source"`
		Edits     []struct {
			NewString string `json:"new_string"`
		} `json:"edits"`
	}
	// A field of the wrong type only loses that field.
	_ = json.Unmarshal(input, &in)
	texts := []string{in.Content, in.NewString, in.NewSource}
	for _, edit := range in.Edits {
		texts = append(texts, edit.NewString)
	}
	return nil, slices.DeleteFunc(texts, func(s string) bool { return s == "" })
}

var (
	versionName = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
	aiAgent     = regexp.MustCompile(`^claude-code_(\d+)-(\d+)-(\d+)_`)
	semver      = regexp.MustCompile(`\d+\.\d+\.\d+`)
)

// Present looks for the claude command, or the directory Claude Code keeps its
// settings in.
func (Adapter) Present() bool {
	if _, err := exec.LookPath("claude"); err == nil {
		return true
	}
	dir, err := ConfigDir()
	if err != nil {
		return false
	}
	info, err := os.Stat(dir)
	return err == nil && info.IsDir()
}

// AgentVersion runs claude --version.
func (Adapter) AgentVersion(ctx context.Context) string {
	output, err := InstalledVersion(ctx)
	if err != nil {
		return ""
	}
	return semver.FindString(output)
}

// Version reads the Claude Code version from the environment, if it is there.
// Neither variable is documented for hooks.
func (Adapter) Version(getenv func(string) string) string {
	if v := filepath.Base(getenv("CLAUDE_CODE_EXECPATH")); versionName.MatchString(v) {
		return v
	}
	if m := aiAgent.FindStringSubmatch(getenv("AI_AGENT")); m != nil {
		return m[1] + "." + m[2] + "." + m[3]
	}
	return ""
}

// SettingsFile is the user's settings.json, or the project's local settings.
func (Adapter) SettingsFile(project bool) (string, error) {
	if project {
		dir, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("find working directory: %w", err)
		}
		return filepath.Join(dir, ".claude", "settings.local.json"), nil
	}
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "settings.json"), nil
}

// SettingsFiles are the settings Claude Code reads for this directory.
func (a Adapter) SettingsFiles() ([]string, error) {
	user, err := a.SettingsFile(false)
	if err != nil {
		return nil, err
	}
	local, err := a.SettingsFile(true)
	if err != nil {
		return nil, err
	}
	files := []string{user, filepath.Join(filepath.Dir(local), "settings.json"), local}
	// In the home directory the project's settings.json is the user's.
	return slices.Compact(files), nil
}

func (Adapter) PlanInstall(path string, opts provider.InstallOptions) (settings.Change, error) {
	endpoint := ""
	if opts.Usage {
		if opts.Project {
			return settings.Change{}, errors.New("--usage needs the user settings: Claude Code ignores telemetry exporter variables in project files")
		}
		endpoint = DefaultLogsEndpoint
	}
	return PlanInstall(path, opts.Binary, endpoint)
}

func (Adapter) PlanUninstall(path string) (settings.Change, error) { return PlanUninstall(path) }

func (Adapter) Registered(path string) (map[string][]string, error) {
	return RegisteredHandlers(path)
}

func (Adapter) UsageNote() string {
	return "Usage is recorded only while `agentpulse serve` runs. " +
		"Restart running Claude Code sessions to start sending it."
}

// Diagnose reports whether settings stop the hooks from running.
func (a Adapter) Diagnose(ctx context.Context) []provider.Check {
	var out []provider.Check
	files, err := a.SettingsFiles()
	if err != nil {
		return []provider.Check{{Level: provider.Fail, Text: "settings: " + err.Error()}}
	}
	managed := ManagedSettings()
	for _, file := range append(files, managed) {
		// An unreadable file is reported by the hooks check, or is not ours.
		if on, err := settingTrue(file, "disableAllHooks"); err == nil && on {
			out = append(out, provider.Check{Level: provider.Fail,
				Text:   "hooks enabled: disableAllHooks is true in " + file,
				Remedy: "remove disableAllHooks from " + file})
		}
	}
	if len(out) == 0 {
		out = append(out, provider.Check{Text: "hooks enabled: disableAllHooks is not set"})
	}

	switch on, err := settingTrue(managed, "allowManagedHooksOnly"); {
	case err != nil:
		out = append(out, provider.Check{Level: provider.Warn,
			Text: "managed settings: " + err.Error(), Remedy: "ask your administrator"})
	case on:
		out = append(out, provider.Check{Level: provider.Warn,
			Text:   "managed settings: allowManagedHooksOnly in " + managed + " may block these hooks",
			Remedy: "ask your administrator to allow these hooks"})
	default:
		out = append(out, provider.Check{Text: "managed settings: hooks are not restricted"})
	}
	return out
}

// settingTrue reports whether a top-level boolean setting is on.
func settingTrue(path, key string) (bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read %s: %w", path, err)
	}
	var values map[string]json.RawMessage // read only, never written back
	if err := json.Unmarshal(data, &values); err != nil {
		return false, fmt.Errorf("parse %s: %w", path, err)
	}
	return string(values[key]) == "true", nil
}

func versionParts(v string) []int {
	var parts []int
	for _, s := range strings.Split(v, ".") {
		n, _ := strconv.Atoi(s) // semver matched digits
		parts = append(parts, n)
	}
	return parts
}

// CheckVersion reports whether this Claude Code is one AgentPulse has been
// tested with.
func (Adapter) CheckVersion(ctx context.Context) provider.Check {
	output, err := InstalledVersion(ctx)
	v := semver.FindString(output)
	switch {
	case err != nil || v == "":
		return provider.Check{Level: provider.Warn, Text: "claude version: could not be read",
			Remedy: "install Claude Code, or add it to PATH"}
	case slices.Compare(versionParts(v), versionParts(TestedVersion)) > 0:
		return provider.Check{Level: provider.Warn,
			Text:   fmt.Sprintf("claude version: %s is newer than the tested %s", v, TestedVersion),
			Remedy: "check for an AgentPulse update"}
	}
	return provider.Check{Text: fmt.Sprintf("claude version: %s (tested up to %s)", v, TestedVersion)}
}
