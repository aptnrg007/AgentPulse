package claude

import (
	"bytes"
	"errors"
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

// handlerAt is the position of a handler: hooks.<event>[group].hooks[handler].
type handlerAt struct {
	event          string
	group, handler int
	command        string
	args           []string
}

// ownedHandlers lists the AgentPulse handlers in a parsed settings file.
func ownedHandlers(doc []byte, root *settings.Node) []handlerAt {
	hooks := root.Child("hooks")
	if hooks == nil || hooks.Kind != '{' {
		return nil
	}
	var out []handlerAt
	for _, ev := range hooks.Members {
		for g, grp := range ev.Value.Members {
			list := grp.Value.Child("hooks")
			if ev.Value.Kind != '[' || list == nil || list.Kind != '[' {
				continue
			}
			for h, entry := range list.Members {
				command := settings.StringAt(doc, entry.Value.Child("command"))
				var args []string
				if a := entry.Value.Child("args"); a != nil && a.Kind == '[' {
					for _, m := range a.Members {
						args = append(args, settings.StringAt(doc, m.Value))
					}
				}
				if filepath.Base(command) == binaryName && len(args) > 0 && args[0] == "hook" {
					out = append(out, handlerAt{ev.Key, g, h, command, args})
				}
			}
		}
	}
	return out
}

// checkShape rejects a settings file whose hooks AgentPulse cannot safely edit.
func checkShape(root *settings.Node) error {
	hooks := root.Child("hooks")
	if hooks == nil {
		return nil
	}
	if hooks.Kind != '{' {
		return errors.New(`"hooks" is not an object`)
	}
	for _, ev := range hooks.Members {
		if ev.Value.Kind != '[' {
			return fmt.Errorf(`"hooks.%s" is not an array`, ev.Key)
		}
	}
	return nil
}

func load(doc []byte) (*settings.Node, error) {
	root, err := settings.Parse(doc)
	if err != nil {
		return nil, err
	}
	return root, checkShape(root)
}

// removeHandler removes one handler, and then whatever that leaves empty: its
// group, the event, and "hooks" itself.
func removeHandler(doc []byte, root *settings.Node, h handlerAt) []byte {
	hooks := root.Child("hooks")
	ev := hooks.Child(h.event)
	list := ev.Members[h.group].Value.Child("hooks")
	switch {
	case len(list.Members) > 1:
		return settings.RemoveMember(doc, list, h.handler)
	case len(ev.Members) > 1:
		return settings.RemoveMember(doc, ev, h.group)
	case len(hooks.Members) > 1:
		return settings.RemoveMember(doc, hooks, hooks.Get(h.event))
	default:
		return settings.RemoveMember(doc, root, root.Get("hooks"))
	}
}

// installHooks returns doc with exactly one up-to-date handler per event.
func installHooks(doc []byte, binary string) ([]byte, error) {
	if filepath.Base(binary) != binaryName {
		// Uninstall would not recognise it.
		return nil, fmt.Errorf("the binary must be named %q, not %q", binaryName, filepath.Base(binary))
	}
	root, err := load(doc)
	if err != nil {
		return nil, err
	}
	add := func(c *settings.Node, key string, value any) error {
		data, err := settings.Marshal(value)
		if err != nil {
			return err
		}
		if doc, err = settings.AppendMember(doc, root, c, key, data); err != nil {
			return err
		}
		root, err = load(doc)
		return err
	}
	replace := func(n *settings.Node, value any) error {
		data, err := settings.Marshal(value)
		if err != nil {
			return err
		}
		doc = settings.Splice(doc, n.Start, n.End, data)
		root, err = load(doc)
		return err
	}

	if root.Child("hooks") == nil {
		// All at once, in a stable order.
		var all bytes.Buffer
		all.WriteByte('{')
		for i, name := range HookEvents {
			value, err := settings.Marshal([]hookGroup{group(name, binary)})
			if err != nil {
				return nil, err
			}
			if i > 0 {
				all.WriteByte(',')
			}
			fmt.Fprintf(&all, "%q:%s", name, value)
		}
		all.WriteByte('}')
		if doc, err = settings.AppendMember(doc, root, root, "hooks", all.Bytes()); err != nil {
			return nil, err
		}
		_, err = load(doc)
		return doc, err
	}

	for _, name := range HookEvents {
		var mine []handlerAt
		for _, h := range ownedHandlers(doc, root) {
			if h.event == name {
				mine = append(mine, h)
			}
		}
		switch {
		case len(mine) == 0 && root.Child("hooks").Child(name) == nil:
			err = add(root.Child("hooks"), name, []hookGroup{group(name, binary)})
		case len(mine) == 0:
			err = add(root.Child("hooks").Child(name), "", group(name, binary))
		default:
			// Remove duplicates from the last, so earlier positions hold.
			for i := len(mine) - 1; i > 0 && err == nil; i-- {
				doc = removeHandler(doc, root, mine[i])
				root, err = load(doc)
			}
			h := mine[0]
			entry := func() *settings.Node {
				return root.Child("hooks").Child(name).Members[h.group].Value.Child("hooks").Members[h.handler].Value
			}
			// Change only what is stale, keeping anything the user added.
			if err == nil && h.command != binary {
				err = replace(entry().Child("command"), binary)
			}
			if err == nil && !slices.Equal(h.args, hookArgs()) {
				err = replace(entry().Child("args"), hookArgs())
			}
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	return doc, nil
}

// uninstallHooks returns doc without any AgentPulse handler.
func uninstallHooks(doc []byte) ([]byte, error) {
	for {
		root, err := load(doc)
		if err != nil {
			return nil, err
		}
		mine := ownedHandlers(doc, root)
		if len(mine) == 0 {
			return doc, nil
		}
		doc = removeHandler(doc, root, mine[len(mine)-1])
	}
}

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
		if slices.Equal(h.args, hookArgs()) {
			out[h.event] = append(out[h.event], h.command)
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
