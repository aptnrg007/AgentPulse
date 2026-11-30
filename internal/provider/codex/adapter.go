package codex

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
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/aptnrg007/AgentPulse/internal/event"
	"github.com/aptnrg007/AgentPulse/internal/provider"
	"github.com/aptnrg007/AgentPulse/internal/settings"
)

// Adapter is Codex as a provider.
type Adapter struct{}

var (
	_ provider.Provider    = Adapter{}
	_ provider.PostInstall = Adapter{}
)

// InstalledVersion asks the codex command for its version. It is replaced in
// tests.
var InstalledVersion = func(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "codex", "--version").Output()
	if err != nil {
		return "", fmt.Errorf("run codex --version: %w", err)
	}
	return string(out), nil
}

// hookEvents are the events AgentPulse registers for.
var hookEvents = []string{
	"SessionStart", "SessionEnd", "UserPromptSubmit", "PreToolUse", "PostToolUse",
	"PermissionRequest", "Stop", "Interrupt", "SubagentStart", "SubagentStop",
	"PreCompact", "PostCompact", "PreModelRequest", "PostModelRequest",
}

const binaryName = "agentpulse"

func (Adapter) ID() string       { return Provider }
func (Adapter) Command() string  { return "codex" }
func (Adapter) Name() string     { return "Codex" }
func (Adapter) Events() []string { return hookEvents }

func (Adapter) Normalize(raw []byte, receivedAt time.Time) (event.Envelope, error) {
	return Normalize(raw, receivedAt)
}

func (Adapter) Salvage(head, tail []byte) ([]byte, error) { return provider.Salvage(head, tail) }

// Foreign is false: no other agent is known to run Codex's hooks.
func (Adapter) Foreign([]byte, func(string) string) bool { return false }

// Version is unknown: the hook environment does not carry it.
func (Adapter) Version(func(string) string) string { return "" }

// FileInput reads an apply_patch patch, in OpenAI's documented format. Adding
// and updating a file have been seen to work; deleting and several files at once
// have not.
func (Adapter) FileInput(_ string, input json.RawMessage) (paths, written []string) {
	var in struct {
		Command string `json:"command"`
	}
	_ = json.Unmarshal(input, &in) // a field of the wrong type loses the patch
	files, added := readPatch(in.Command)
	if len(files) > 1 {
		paths = files[1:] // the first is the event's target
	}
	if added != "" {
		written = []string{added}
	}
	return paths, written
}

// ConfigDir is Codex's home directory.
func ConfigDir() (string, error) {
	if dir := os.Getenv("CODEX_HOME"); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find home dir: %w", err)
	}
	return filepath.Join(home, ".codex"), nil
}

// Present looks for the codex command or its home directory.
func (Adapter) Present() bool {
	if _, err := exec.LookPath("codex"); err == nil {
		return true
	}
	dir, err := ConfigDir()
	if err != nil {
		return false
	}
	info, err := os.Stat(dir)
	return err == nil && info.IsDir()
}

// SettingsFile is the user's hooks.json, or the project's.
func (Adapter) SettingsFile(project bool) (string, error) {
	if project {
		dir, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("find working directory: %w", err)
		}
		return filepath.Join(dir, ".codex", "hooks.json"), nil
	}
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "hooks.json"), nil
}

// SettingsFiles are the hooks.json files Codex reads here. It also reads hooks
// from config.toml, which AgentPulse does not touch.
func (a Adapter) SettingsFiles() ([]string, error) {
	user, err := a.SettingsFile(false)
	if err != nil {
		return nil, err
	}
	project, err := a.SettingsFile(true)
	if err != nil {
		return nil, err
	}
	return slices.Compact([]string{user, project}), nil
}

// ours matches the command AgentPulse registers, and captures the binary.
var ours = regexp.MustCompile(`^(?:'([^']*)'|([^\s'"]+)) hook codex$`)

// commandBinary is the binary a handler runs, if the handler is AgentPulse's.
func commandBinary(doc []byte, handler *settings.Node) (string, bool) {
	m := ours.FindStringSubmatch(settings.StringAt(doc, handler.Child("command")))
	if m == nil {
		return "", false
	}
	binary := m[1] + m[2]
	return binary, filepath.Base(binary) == binaryName
}

// command is what Codex runs: a single shell string, so the path is quoted.
func command(binary string) string { return "'" + binary + "' hook codex" }

type handler struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	// Timeout is in seconds.
	Timeout int `json:"timeout"`
}

type group struct {
	Hooks []handler `json:"hooks"`
}

func hooks(binary string) settings.Hooks {
	return settings.Hooks{
		Events: hookEvents,
		Group: func(name string) any {
			timeout := 5
			if name == "SessionEnd" || name == "Interrupt" {
				timeout = 3 // the most Codex allows for these
			}
			return group{[]handler{{"command", command(binary), timeout}}}
		},
		Owned: func(doc []byte, h *settings.Node) bool {
			_, owned := commandBinary(doc, h)
			return owned
		},
		Fields: []settings.Field{{Key: "command", Value: command(binary)}},
	}
}

// PlanInstall works out how to register the binary in a hooks.json.
func (Adapter) PlanInstall(path string, opts provider.InstallOptions) (settings.Change, error) {
	if filepath.Base(opts.Binary) != binaryName {
		return settings.Change{}, fmt.Errorf("the binary must be named %q, not %q", binaryName, filepath.Base(opts.Binary))
	}
	if strings.ContainsAny(opts.Binary, "'\n\r") {
		return settings.Change{}, fmt.Errorf("cannot quote the path %q for Codex: move the binary", opts.Binary)
	}
	c, exists, err := settings.Read(path)
	if err != nil {
		return c, err
	}
	doc := c.Before
	if !exists {
		doc, c.Creates = []byte("{}"), true
	}
	if c.After, err = hooks(opts.Binary).Install(doc); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if !exists {
		c.After = append(c.After, '\n')
	}
	return c, nil
}

// PlanUninstall works out how to remove AgentPulse from a hooks.json.
func (Adapter) PlanUninstall(path string) (settings.Change, error) {
	c, exists, err := settings.Read(path)
	if err != nil || !exists {
		return c, err
	}
	if c.After, err = hooks("").Uninstall(c.Before); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	_, err = os.Stat(c.Target() + settings.CreatedSuffix)
	if err == nil && string(c.Before) != string(c.After) {
		c.Deletes = strings.TrimSpace(string(c.After)) == "{}"
	}
	return c, nil
}

// Registered returns, per event, the binaries AgentPulse's handlers run.
func (Adapter) Registered(path string) (map[string][]string, error) {
	out := map[string][]string{}
	c, exists, err := settings.Read(path)
	if err != nil || !exists {
		return out, err
	}
	root, err := settings.Load(c.Before)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for _, at := range hooks("").Find(c.Before, root) {
		binary, _ := commandBinary(c.Before, at.Node)
		out[at.Event] = append(out[at.Event], binary)
	}
	return out, nil
}

// AfterInstall is the step only the user can take.
func (Adapter) AfterInstall() string {
	return "Codex runs new hooks only after you approve them: start codex and run /hooks."
}

// Diagnose checks that hooks are not switched off. Whether they were approved
// cannot be read: no events arriving is the sign.
func (Adapter) Diagnose(context.Context) []provider.Check {
	dir, err := ConfigDir()
	if err != nil {
		return []provider.Check{{Level: provider.Fail, Text: "codex: " + err.Error()}}
	}
	path := filepath.Join(dir, "config.toml")
	var config struct {
		Features struct {
			Hooks      *bool `toml:"hooks"`
			CodexHooks *bool `toml:"codex_hooks"`
		} `toml:"features"`
	}
	if _, err := toml.DecodeFile(path, &config); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return []provider.Check{{Level: provider.Warn, Text: "codex config could not be read: " + path,
			Remedy: "correct " + path}}
	}
	off := func(v *bool) bool { return v != nil && !*v }
	if off(config.Features.Hooks) || off(config.Features.CodexHooks) {
		return []provider.Check{{Level: provider.Fail, Text: "codex hooks are switched off in " + path,
			Remedy: "remove `hooks = false` from [features]"}}
	}
	return []provider.Check{{Text: "codex hooks are not switched off; approve them in Codex with /hooks"}}
}

var semver = regexp.MustCompile(`\d+\.\d+\.\d+`)

// AgentVersion runs codex --version.
func (Adapter) AgentVersion(ctx context.Context) string {
	output, err := InstalledVersion(ctx)
	if err != nil {
		return ""
	}
	return semver.FindString(output)
}

// CheckVersion compares the installed Codex with the tested one. Older ones
// lack some events.
func (a Adapter) CheckVersion(ctx context.Context) provider.Check {
	v := a.AgentVersion(ctx)
	if v == "" {
		return provider.Check{Level: provider.Warn, Text: "codex version: could not be read",
			Remedy: "install Codex, or add it to PATH"}
	}
	parts := func(s string) []int {
		var out []int
		for _, p := range strings.Split(s, ".") {
			n, _ := strconv.Atoi(p) // semver matched digits
			out = append(out, n)
		}
		return out
	}
	switch c := slices.Compare(parts(v), parts(TestedVersion)); {
	case c < 0:
		return provider.Check{Level: provider.Warn,
			Text:   fmt.Sprintf("codex version: %s is older than the tested %s: token usage and some events may be missing", v, TestedVersion),
			Remedy: "update Codex"}
	case c > 0:
		return provider.Check{Level: provider.Warn,
			Text:   fmt.Sprintf("codex version: %s is newer than the tested %s", v, TestedVersion),
			Remedy: "check for an AgentPulse update"}
	}
	return provider.Check{Text: fmt.Sprintf("codex version: %s (tested up to %s)", v, TestedVersion)}
}

// Capabilities does not yet differ between versions.
func (Adapter) Capabilities(string) []provider.Capability {
	yes := func(name, note string) provider.Capability {
		return provider.Capability{Name: name, Support: provider.Yes, Note: note}
	}
	partial := func(name, note string) provider.Capability {
		return provider.Capability{Name: name, Support: provider.Partial, Note: note}
	}
	no := func(name, note string) provider.Capability {
		return provider.Capability{Name: name, Support: provider.No, Note: note}
	}
	return []provider.Capability{
		yes(provider.Prompts, ""),
		partial(provider.ToolEvents, "web search was recorded; other hosted tools may run no hooks"),
		yes(provider.ToolOutput, "scanned for secrets, never stored"),
		no(provider.ToolOutcomes, "Codex does not say whether a tool succeeded"),
		yes(provider.FileOperations, "apply_patch"),
		yes(provider.PermissionRequests, ""),
		no(provider.PermissionDecisions, "a denial arrives as an interrupt, like pressing Esc"),
		yes(provider.ModelEvents, ""),
		yes(provider.TokenUsage, "from the hooks; nothing to set up"),
		no(provider.ReportedCost, "Codex reports no cost; an estimate needs the model in the price table"),
		yes(provider.Subagents, ""),
		yes(provider.SessionEnd, "when Codex closes, or after 30 idle minutes"),
		yes(provider.Compaction, "manual compaction seen"),
		no(provider.PromptBlocking, "not built yet"),
	}
}
