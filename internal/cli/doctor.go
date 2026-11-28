package cli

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

	"github.com/spf13/cobra"

	"github.com/aptnrg007/AgentPulse/internal/config"
	"github.com/aptnrg007/AgentPulse/internal/provider/claude"
	"github.com/aptnrg007/AgentPulse/internal/store"
)

// staleAfter is how old the latest event may be before doctor remarks on it.
const staleAfter = 7 * 24 * time.Hour

// These are replaced in tests.
var (
	managedSettings = func() string {
		if runtime.GOOS == "darwin" {
			return "/Library/Application Support/ClaudeCode/managed-settings.json"
		}
		return "/etc/claude-code/managed-settings.json"
	}
	claudeVersion = func(ctx context.Context) (string, error) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "claude", "--version").Output()
		if err != nil {
			return "", fmt.Errorf("run claude --version: %w", err)
		}
		return string(out), nil
	}
)

type level int

const (
	pass level = iota
	warn
	failed
)

type finding struct {
	level  level
	text   string
	remedy string
}

func ok(format string, args ...any) finding {
	return finding{level: pass, text: fmt.Sprintf(format, args...)}
}

func bad(l level, remedy, format string, args ...any) finding {
	return finding{level: l, text: fmt.Sprintf(format, args...), remedy: remedy}
}

func doctorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check that recording works",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			findings, err := diagnose(cmd.Context())
			if err != nil {
				return err
			}
			failures := 0
			var b strings.Builder
			for _, f := range findings {
				fmt.Fprintf(&b, "%s %s\n", [...]string{"✓", "!", "✗"}[f.level], printable(f.text, 0))
				if f.remedy != "" {
					fmt.Fprintf(&b, "    fix: %s\n", printable(f.remedy, 0))
				}
				if f.level == failed {
					failures++
				}
			}
			if _, err := fmt.Fprint(cmd.OutOrStdout(), b.String()); err != nil {
				return err
			}
			if failures > 0 {
				return fmt.Errorf("%d checks failed", failures)
			}
			return nil
		},
	}
}

func diagnose(ctx context.Context) ([]finding, error) {
	home, err := config.Home()
	if err != nil {
		return nil, err
	}
	var out []finding
	if _, err := config.Load(home); err != nil {
		out = append(out, bad(failed, "correct or remove "+config.Path(home), "config: %v", err))
	}
	hooks, err := checkHooks()
	if err != nil {
		return nil, err
	}
	out = append(out, hooks...)
	disabled, err := checkDisabled()
	if err != nil {
		return nil, err
	}
	out = append(out, disabled...)
	out = append(out, checkDatabase(ctx, home)...)
	spool, err := checkSpool(home)
	if err != nil {
		return nil, err
	}
	out = append(out, spool...)
	return append(out, checkVersion(ctx)), nil
}

const reinstall = "run: agentpulse install claude"

func checkHooks() ([]finding, error) {
	reg, err := findRegistration()
	if err != nil {
		return nil, err
	}
	var out []finding
	for _, p := range reg.problems {
		out = append(out, bad(failed, "correct the JSON in that file", "settings: %v", p))
	}

	self, err := executable()
	if err != nil {
		return nil, err
	}
	switch {
	case len(reg.commands) == 0:
		out = append(out, bad(failed, reinstall, "hook binary: no hooks are installed"))
	default:
		for _, command := range reg.commands {
			info, err := os.Stat(command)
			resolved, resolveErr := filepath.EvalSymlinks(command)
			switch {
			case err != nil || resolveErr != nil || info.IsDir() || info.Mode().Perm()&0o111 == 0:
				out = append(out, bad(failed, reinstall, "hook binary: %s is missing or not executable", command))
			case resolved != self:
				out = append(out, bad(failed, reinstall, "hook binary: settings run %s, this is %s", command, self))
			default:
				out = append(out, ok("hook binary: %s", command))
			}
		}
	}

	if missing := reg.missing(); len(missing) > 0 {
		out = append(out, bad(failed, reinstall, "hook events: %d of %d not registered: %s",
			len(missing), len(claude.HookEvents), strings.Join(missing, ", ")))
	} else {
		out = append(out, ok("hook events: all %d registered", len(claude.HookEvents)))
	}
	return out, nil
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
	var settings map[string]json.RawMessage // read only, never written back
	if err := json.Unmarshal(data, &settings); err != nil {
		return false, fmt.Errorf("parse %s: %w", path, err)
	}
	return string(settings[key]) == "true", nil
}

func checkDisabled() ([]finding, error) {
	files, err := settingsFiles()
	if err != nil {
		return nil, err
	}
	var out []finding
	for _, file := range append(files, managedSettings()) {
		// An unreadable file is reported by the hooks check, or is not ours.
		if on, err := settingTrue(file, "disableAllHooks"); err == nil && on {
			out = append(out, bad(failed, "remove disableAllHooks from "+file, "hooks enabled: disableAllHooks is true in %s", file))
		}
	}
	if len(out) == 0 {
		out = append(out, ok("hooks enabled: disableAllHooks is not set"))
	}

	managed := managedSettings()
	switch on, err := settingTrue(managed, "allowManagedHooksOnly"); {
	case err != nil:
		out = append(out, bad(warn, "ask your administrator", "managed settings: %v", err))
	case on:
		out = append(out, bad(warn, "ask your administrator to allow these hooks",
			"managed settings: allowManagedHooksOnly in %s may block these hooks", managed))
	default:
		out = append(out, ok("managed settings: hooks are not restricted"))
	}
	return out, nil
}

func checkDatabase(ctx context.Context, home string) []finding {
	path := filepath.Join(home, store.DBFile)
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return []finding{bad(warn, "use Claude Code with the hooks installed", "database: nothing recorded yet")}
	}
	restore := "check the permissions of " + path + ", or move it aside to start afresh"
	db, err := store.Open(ctx, path)
	if err != nil {
		return []finding{bad(failed, restore, "database: %v", err)}
	}
	defer db.Close()
	if err := db.QuickCheck(ctx); err != nil {
		return []finding{bad(failed, restore, "database: %v", err)}
	}
	stats, err := db.Stats(ctx)
	if err != nil {
		return []finding{bad(failed, restore, "database: %v", err)}
	}
	out := []finding{ok("database: quick_check passed, %d events", stats.Events)}
	switch age := now().Sub(stats.LastEvent); {
	case stats.Events == 0:
		out = append(out, bad(warn, "use Claude Code with the hooks installed", "last event: none yet"))
	case age > staleAfter:
		out = append(out, bad(warn, "start a Claude Code session and check again",
			"last event: %d days ago", int(age.Hours()/24)))
	default:
		out = append(out, ok("last event: %s", timestamp(stats.LastEvent)))
	}
	return out
}

func checkSpool(home string) ([]finding, error) {
	files, err := store.SpoolFiles(home)
	if err != nil {
		return nil, err
	}
	var out []finding
	if len(files) > 0 {
		out = append(out, bad(failed, "run: agentpulse status (see "+filepath.Join(home, "logs", "hook.log")+")",
			"spool: %d files waiting to be stored", len(files)))
	} else {
		out = append(out, ok("spool: empty"))
	}
	if info, err := os.Stat(store.RejectedPath(home)); err == nil && info.Size() > 0 {
		out = append(out, bad(warn, "inspect, then delete the file",
			"spool: some lines could not be stored, kept in %s", store.RejectedPath(home)))
	}
	return out, nil
}

var semver = regexp.MustCompile(`\d+\.\d+\.\d+`)

func versionParts(v string) []int {
	var parts []int
	for _, s := range strings.Split(v, ".") {
		n, _ := strconv.Atoi(s) // semver matched digits
		parts = append(parts, n)
	}
	return parts
}

func checkVersion(ctx context.Context) finding {
	output, err := claudeVersion(ctx)
	v := semver.FindString(output)
	switch {
	case err != nil || v == "":
		return bad(warn, "install Claude Code, or add it to PATH", "claude version: could not be read")
	case slices.Compare(versionParts(v), versionParts(claude.TestedVersion)) > 0:
		return bad(warn, "check for an AgentPulse update",
			"claude version: %s is newer than the tested %s", v, claude.TestedVersion)
	}
	return ok("claude version: %s (tested up to %s)", v, claude.TestedVersion)
}
