package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/aptnrg007/AgentPulse/internal/config"
	"github.com/aptnrg007/AgentPulse/internal/policy"
	"github.com/aptnrg007/AgentPulse/internal/provider"
	"github.com/aptnrg007/AgentPulse/internal/store"
)

// staleAfter is how old the latest event may be before doctor remarks on it.
const staleAfter = 7 * 24 * time.Hour

type finding = provider.Check

const (
	pass   = provider.Pass
	warn   = provider.Warn
	failed = provider.Fail
)

func ok(format string, args ...any) finding {
	return finding{Level: pass, Text: fmt.Sprintf(format, args...)}
}

func bad(l provider.Level, remedy, format string, args ...any) finding {
	return finding{Level: l, Text: fmt.Sprintf(format, args...), Remedy: remedy}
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
				fmt.Fprintf(&b, "%s %s\n", [...]string{"✓", "!", "✗"}[f.Level], printable(f.Text, 0))
				if f.Remedy != "" {
					fmt.Fprintf(&b, "    fix: %s\n", printable(f.Remedy, 0))
				}
				if f.Level == failed {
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
	// A broken policy lets everything through without a word: say so here.
	if p, err := policy.Load(home); err != nil {
		out = append(out, bad(failed, "run: agentpulse policy set prompts <skip|warn|block>", "prompt policy: %v", err))
	} else if p.Prompts != policy.Skip || p.Notices {
		out = append(out, ok("policy: prompts %s, notices %t", p.Prompts, p.Notices))
	}
	regs, err := registrations()
	if err != nil {
		return nil, err
	}
	for _, reg := range regs {
		hooks, err := checkHooks(reg)
		if err != nil {
			return nil, err
		}
		hooks = append(hooks, reg.provider.Diagnose(ctx)...)
		hooks = append(hooks, capabilityCheck(reg.provider))
		// With several agents, each line says which it is about.
		if len(regs) > 1 {
			for i := range hooks {
				hooks[i].Text = reg.provider.Name() + ": " + hooks[i].Text
			}
		}
		out = append(out, hooks...)
	}
	out = append(out, checkDatabase(ctx, home, regs[0].provider.Name())...)
	spool, err := checkSpool(home)
	if err != nil {
		return nil, err
	}
	out = append(out, spool...)
	for _, reg := range regs {
		out = append(out, reg.provider.CheckVersion(ctx))
	}
	return out, nil
}

func checkHooks(reg registration) ([]finding, error) {
	reinstall := "run: agentpulse install " + reg.provider.Command()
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
			len(missing), len(reg.provider.Events()), strings.Join(missing, ", ")))
	} else {
		out = append(out, ok("hook events: all %d registered", len(reg.provider.Events())))
	}
	return out, nil
}

func checkDatabase(ctx context.Context, home, agent string) []finding {
	path := filepath.Join(home, store.DBFile)
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return []finding{bad(warn, "use "+agent+" with the hooks installed", "database: nothing recorded yet")}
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
		out = append(out, bad(warn, "use "+agent+" with the hooks installed", "last event: none yet"))
	case age > staleAfter:
		out = append(out, bad(warn, "start a "+agent+" session and check again",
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
