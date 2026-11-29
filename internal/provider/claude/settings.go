package claude

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/aptnrg007/AgentPulse/internal/settings"
)

// HookEvents are the events AgentPulse registers for.
var HookEvents = []string{
	"SessionStart", "SessionEnd", "UserPromptSubmit", "PreToolUse", "PostToolUse",
	"PostToolUseFailure", "PermissionRequest", "PermissionDenied", "SubagentStart",
	"SubagentStop", "Stop", "StopFailure", "PreCompact", "PostCompact", "Notification",
}

// toolEvents are registered with a matcher.
var toolEvents = []string{
	"PreToolUse", "PostToolUse", "PostToolUseFailure", "PermissionRequest", "PermissionDenied",
}

// binaryName is how an AgentPulse handler is recognised.
const binaryName = "agentpulse"

type hookHandler struct {
	Type    string   `json:"type"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
	Timeout int      `json:"timeout"`
}

type hookGroup struct {
	Matcher string        `json:"matcher,omitempty"`
	Hooks   []hookHandler `json:"hooks"`
}

func hookArgs() []string { return []string{"hook", "claude"} }

func group(eventName, binary string) hookGroup {
	g := hookGroup{Hooks: []hookHandler{{Type: "command", Command: binary, Args: hookArgs(), Timeout: 5}}}
	if slices.Contains(toolEvents, eventName) {
		g.Matcher = "*"
	}
	return g
}

// claudeHooks describes AgentPulse's handlers in Claude Code's settings.
func claudeHooks(binary string) settings.Hooks {
	return settings.Hooks{
		Events: HookEvents,
		Group:  func(name string) any { return group(name, binary) },
		Owned: func(doc []byte, handler *settings.Node) bool {
			_, _, ours := handlerCommand(doc, handler)
			return ours
		},
		Fields: []settings.Field{{Key: "command", Value: binary}, {Key: "args", Value: hookArgs()}},
	}
}

// handlerCommand reads a handler, and says whether it is AgentPulse's.
func handlerCommand(doc []byte, handler *settings.Node) (command string, args []string, ours bool) {
	command = settings.StringAt(doc, handler.Child("command"))
	if a := handler.Child("args"); a != nil && a.Kind == '[' {
		for _, m := range a.Members {
			args = append(args, settings.StringAt(doc, m.Value))
		}
	}
	return command, args, filepath.Base(command) == binaryName && len(args) > 0 && args[0] == "hook"
}

// ownedHandlers lists the AgentPulse handlers in a parsed settings file.
func ownedHandlers(doc []byte, root *settings.Node) []settings.HandlerAt {
	return claudeHooks("").Find(doc, root)
}

func load(doc []byte) (*settings.Node, error) { return settings.Load(doc) }

// installHooks returns doc with exactly one up-to-date handler per event.
func installHooks(doc []byte, binary string) ([]byte, error) {
	if filepath.Base(binary) != binaryName {
		// Uninstall would not recognise it.
		return nil, fmt.Errorf("the binary must be named %q, not %q", binaryName, filepath.Base(binary))
	}
	return claudeHooks(binary).Install(doc)
}

// uninstallHooks returns doc without any AgentPulse handler.
func uninstallHooks(doc []byte) ([]byte, error) { return claudeHooks("").Uninstall(doc) }

// Change is a pending edit of a settings file.
type Change = settings.Change

// createdSuffix marks a settings file that install created.
const createdSuffix = settings.CreatedSuffix

// PlanInstall works out how to register binary in the settings file at path.
// With a telemetry endpoint it also sets the env variables that export usage.
func PlanInstall(path, binary, endpoint string) (Change, error) {
	c, exists, err := settings.Read(path)
	if err != nil {
		return c, err
	}
	doc := c.Before
	if !exists {
		doc = []byte("{}")
		c.Creates = true
	}
	if c.After, err = installHooks(doc, binary); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if endpoint != "" {
		after, added, err := installEnv(c.After, endpoint)
		if err != nil {
			return c, fmt.Errorf("%s: %w", path, err)
		}
		c.After = after
		if len(added) > 0 {
			before, err := addedKeys(c.Target())
			if err != nil {
				return c, err
			}
			keys, err := settings.Marshal(slices.Compact(slices.Concat(before, added)))
			if err != nil {
				return c, err
			}
			c.Marks = []settings.Mark{{Suffix: envSuffix, Data: keys}}
		}
	}
	if !exists {
		c.After = append(c.After, '\n')
	}
	return c, nil
}

// PlanUninstall works out how to remove AgentPulse from the file at path.
func PlanUninstall(path string) (Change, error) {
	c, exists, err := settings.Read(path)
	if err != nil || !exists {
		return c, err
	}
	keys, err := addedKeys(c.Target())
	if err != nil {
		return c, err
	}
	doc, err := uninstallEnv(c.Before, keys, DefaultLogsEndpoint)
	if err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if len(keys) > 0 {
		c.Marks = []settings.Mark{{Suffix: envSuffix}}
	}
	if c.After, err = uninstallHooks(doc); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if _, err := os.Stat(c.Target() + createdSuffix); err == nil && !bytes.Equal(c.Before, c.After) {
		c.Deletes = string(bytes.TrimSpace(c.After)) == "{}"
	}
	return c, nil
}

// RegisteredHandlers returns, per event, the commands of the AgentPulse
// handlers in the settings file at path. A missing file has none.
func RegisteredHandlers(path string) (map[string][]string, error) {
	c, exists, err := settings.Read(path)
	if err != nil || !exists {
		return map[string][]string{}, err
	}
	root, err := load(c.Before)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	out := map[string][]string{}
	for _, h := range ownedHandlers(c.Before, root) {
		if command, args, _ := handlerCommand(c.Before, h.Node); slices.Equal(args, hookArgs()) {
			out[h.Event] = append(out[h.Event], command)
		}
	}
	return out, nil
}

// ConfigDir is Claude Code's user configuration directory.
func ConfigDir() (string, error) {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find home dir: %w", err)
	}
	return filepath.Join(home, ".claude"), nil
}
