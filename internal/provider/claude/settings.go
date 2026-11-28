package claude

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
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
func ownedHandlers(doc []byte, root *node) []handlerAt {
	hooks := root.child("hooks")
	if hooks == nil || hooks.kind != '{' {
		return nil
	}
	var out []handlerAt
	for _, ev := range hooks.members {
		for g, grp := range ev.value.members {
			list := grp.value.child("hooks")
			if ev.value.kind != '[' || list == nil || list.kind != '[' {
				continue
			}
			for h, entry := range list.members {
				command := stringAt(doc, entry.value.child("command"))
				var args []string
				if a := entry.value.child("args"); a != nil && a.kind == '[' {
					for _, m := range a.members {
						args = append(args, stringAt(doc, m.value))
					}
				}
				if filepath.Base(command) == binaryName && len(args) > 0 && args[0] == "hook" {
					out = append(out, handlerAt{ev.key, g, h, command, args})
				}
			}
		}
	}
	return out
}

// checkShape rejects a settings file whose hooks AgentPulse cannot safely edit.
func checkShape(root *node) error {
	hooks := root.child("hooks")
	if hooks == nil {
		return nil
	}
	if hooks.kind != '{' {
		return errors.New(`"hooks" is not an object`)
	}
	for _, ev := range hooks.members {
		if ev.value.kind != '[' {
			return fmt.Errorf(`"hooks.%s" is not an array`, ev.key)
		}
	}
	return nil
}

func load(doc []byte) (*node, error) {
	root, err := parseDocument(doc)
	if err != nil {
		return nil, err
	}
	return root, checkShape(root)
}

// removeHandler removes one handler, and then whatever that leaves empty: its
// group, the event, and "hooks" itself.
func removeHandler(doc []byte, root *node, h handlerAt) []byte {
	hooks := root.child("hooks")
	ev := hooks.child(h.event)
	list := ev.members[h.group].value.child("hooks")
	switch {
	case len(list.members) > 1:
		return removeMember(doc, list, h.handler)
	case len(ev.members) > 1:
		return removeMember(doc, ev, h.group)
	case len(hooks.members) > 1:
		return removeMember(doc, hooks, hooks.get(h.event))
	default:
		return removeMember(doc, root, root.get("hooks"))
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
	add := func(c *node, key string, value any) error {
		data, err := marshal(value)
		if err != nil {
			return err
		}
		if doc, err = appendMember(doc, root, c, key, data); err != nil {
			return err
		}
		root, err = load(doc)
		return err
	}
	replace := func(n *node, value any) error {
		data, err := marshal(value)
		if err != nil {
			return err
		}
		doc = splice(doc, n.start, n.end, data)
		root, err = load(doc)
		return err
	}

	if root.child("hooks") == nil {
		// All at once, in a stable order.
		var all bytes.Buffer
		all.WriteByte('{')
		for i, name := range HookEvents {
			value, err := marshal([]hookGroup{group(name, binary)})
			if err != nil {
				return nil, err
			}
			if i > 0 {
				all.WriteByte(',')
			}
			fmt.Fprintf(&all, "%q:%s", name, value)
		}
		all.WriteByte('}')
		if doc, err = appendMember(doc, root, root, "hooks", all.Bytes()); err != nil {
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
		case len(mine) == 0 && root.child("hooks").child(name) == nil:
			err = add(root.child("hooks"), name, []hookGroup{group(name, binary)})
		case len(mine) == 0:
			err = add(root.child("hooks").child(name), "", group(name, binary))
		default:
			// Remove duplicates from the last, so earlier positions hold.
			for i := len(mine) - 1; i > 0 && err == nil; i-- {
				doc = removeHandler(doc, root, mine[i])
				root, err = load(doc)
			}
			h := mine[0]
			entry := func() *node {
				return root.child("hooks").child(name).members[h.group].value.child("hooks").members[h.handler].value
			}
			// Change only what is stale, keeping anything the user added.
			if err == nil && h.command != binary {
				err = replace(entry().child("command"), binary)
			}
			if err == nil && !slices.Equal(h.args, hookArgs()) {
				err = replace(entry().child("args"), hookArgs())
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

func stringAt(doc []byte, n *node) string {
	var s string
	if n != nil && n.kind == '"' {
		_ = json.Unmarshal(doc[n.start:n.end], &s) // a valid string always decodes
	}
	return s
}

// Change is a pending edit of a settings file.
type Change struct {
	Path          string
	Before, After []byte
	// Creates and Deletes say that the file appears or disappears.
	Creates, Deletes bool

	target string // Path with symlinks resolved
	info   fs.FileInfo
	// envKeys, if not nil, replaces the list of env keys install added. An
	// empty list removes it.
	envKeys []string
}

// Empty reports that there is nothing to do.
func (c Change) Empty() bool { return !c.Creates && !c.Deletes && bytes.Equal(c.Before, c.After) }

const (
	backupInfix = ".agentpulse-bak."
	keptBackups = 5
	// createdSuffix marks a settings file that install created, so that
	// uninstall can delete it again.
	createdSuffix = ".agentpulse-created"
)

func read(path string) (Change, bool, error) {
	c := Change{Path: path, target: path}
	// Edit what a symlink points to, rather than replace the link.
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		c.target = resolved
	} else if !errors.Is(err, fs.ErrNotExist) {
		return c, false, fmt.Errorf("resolve %s: %w", path, err)
	}
	info, err := os.Stat(c.target)
	if errors.Is(err, fs.ErrNotExist) {
		return c, false, nil
	}
	if err != nil {
		return c, false, fmt.Errorf("stat %s: %w", path, err)
	}
	c.info = info
	if c.Before, err = os.ReadFile(c.target); err != nil {
		return c, false, fmt.Errorf("read %s: %w", path, err)
	}
	return c, true, nil
}

// PlanInstall works out how to register binary in the settings file at path.
// With a telemetry endpoint it also sets the env variables that export usage.
func PlanInstall(path, binary, endpoint string) (Change, error) {
	c, exists, err := read(path)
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
			before, err := addedKeys(c.target)
			if err != nil {
				return c, err
			}
			c.envKeys = slices.Compact(slices.Concat(before, added))
		}
	}
	if !exists {
		c.After = append(c.After, '\n')
	}
	return c, nil
}

// PlanUninstall works out how to remove AgentPulse from the file at path.
func PlanUninstall(path string) (Change, error) {
	c, exists, err := read(path)
	if err != nil || !exists {
		return c, err
	}
	keys, err := addedKeys(c.target)
	if err != nil {
		return c, err
	}
	doc, err := uninstallEnv(c.Before, keys, DefaultLogsEndpoint)
	if err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if len(keys) > 0 {
		c.envKeys = []string{}
	}
	if c.After, err = uninstallHooks(doc); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if _, err := os.Stat(c.target + createdSuffix); err == nil && !bytes.Equal(c.Before, c.After) {
		c.Deletes = string(bytes.TrimSpace(c.After)) == "{}"
	}
	return c, nil
}

// Apply backs the file up and writes the change atomically, then reads it back.
// It refuses if the file changed since it was planned. It returns the backup's
// path, if one was made.
func (c Change) Apply() (string, error) {
	if c.Empty() {
		return "", nil
	}
	if err := os.MkdirAll(filepath.Dir(c.target), 0o700); err != nil {
		return "", fmt.Errorf("create directory: %w", err)
	}
	mode := fs.FileMode(0o600)
	backup := ""
	if c.info != nil {
		mode = c.info.Mode().Perm()
		var err error
		if backup, err = writeBackup(c.target, c.Before, mode); err != nil {
			return "", err
		}
	}
	if c.Deletes {
		if err := c.unchanged(); err != nil {
			return backup, err
		}
		if err := errors.Join(os.Remove(c.target), os.Remove(c.target+createdSuffix)); err != nil {
			return backup, fmt.Errorf("delete %s: %w", c.Path, err)
		}
		return backup, c.saveEnvKeys()
	}

	tmp, err := os.CreateTemp(filepath.Dir(c.target), ".agentpulse-tmp-*")
	if err != nil {
		return backup, fmt.Errorf("create temp file: %w", err)
	}
	defer os.Remove(tmp.Name()) // fails harmlessly once renamed
	_, werr := tmp.Write(c.After)
	if err := errors.Join(werr, tmp.Chmod(mode), tmp.Sync(), tmp.Close()); err != nil {
		return backup, fmt.Errorf("write temp file: %w", err)
	}
	// Checked as late as possible.
	if err := c.unchanged(); err != nil {
		return backup, err
	}
	if err := os.Rename(tmp.Name(), c.target); err != nil {
		return backup, fmt.Errorf("replace %s: %w", c.Path, err)
	}

	written, err := os.ReadFile(c.target)
	if err != nil {
		return backup, fmt.Errorf("verify %s: %w", c.Path, err)
	}
	if !bytes.Equal(written, c.After) {
		return backup, fmt.Errorf("verify %s: contents differ from what was written; backup at %s", c.Path, backup)
	}
	if c.Creates {
		if err := os.WriteFile(c.target+createdSuffix, nil, 0o600); err != nil {
			return backup, fmt.Errorf("mark %s as created: %w", c.Path, err)
		}
	}
	return backup, c.saveEnvKeys()
}

func (c Change) saveEnvKeys() error {
	switch {
	case c.envKeys == nil:
		return nil
	case len(c.envKeys) == 0:
		if err := os.Remove(c.target + envSuffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove added env keys: %w", err)
		}
		return nil
	}
	data, err := marshal(c.envKeys)
	if err != nil {
		return err
	}
	if err := os.WriteFile(c.target+envSuffix, data, 0o600); err != nil {
		return fmt.Errorf("save added env keys: %w", err)
	}
	return nil
}

func (c Change) unchanged() error {
	info, err := os.Stat(c.target)
	switch {
	case c.info == nil && errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return fmt.Errorf("stat %s: %w", c.Path, err)
	case c.info == nil || !info.ModTime().Equal(c.info.ModTime()) || info.Size() != c.info.Size():
		return fmt.Errorf("%s changed while it was being edited; run the command again", c.Path)
	}
	return nil
}

// writeBackup saves data beside path and prunes all but the newest backups.
func writeBackup(path string, data []byte, mode fs.FileMode) (string, error) {
	var backup string
	for stamp := time.Now().Unix(); ; stamp++ {
		backup = path + backupInfix + strconv.FormatInt(stamp, 10)
		f, err := os.OpenFile(backup, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if errors.Is(err, fs.ErrExist) {
			continue // never overwrite an earlier backup
		}
		if err != nil {
			return "", fmt.Errorf("create backup: %w", err)
		}
		_, werr := f.Write(data)
		if err := errors.Join(werr, f.Close()); err != nil {
			return "", fmt.Errorf("write backup: %w", err)
		}
		break
	}

	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return "", fmt.Errorf("list backups: %w", err)
	}
	var stamps []int64
	prefix := filepath.Base(path) + backupInfix
	for _, e := range entries {
		if rest, ok := strings.CutPrefix(e.Name(), prefix); ok {
			if n, err := strconv.ParseInt(rest, 10, 64); err == nil {
				stamps = append(stamps, n)
			}
		}
	}
	slices.Sort(stamps)
	for _, n := range stamps[:max(0, len(stamps)-keptBackups)] {
		if err := os.Remove(path + backupInfix + strconv.FormatInt(n, 10)); err != nil {
			return "", fmt.Errorf("prune backups: %w", err)
		}
	}
	return backup, nil
}

// RegisteredHandlers returns, per event, the commands of the AgentPulse
// handlers in the settings file at path. A missing file has none.
func RegisteredHandlers(path string) (map[string][]string, error) {
	c, exists, err := read(path)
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
