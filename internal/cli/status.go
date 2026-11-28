package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/aptnrg007/AgentPulse/internal/provider/claude"
	"github.com/aptnrg007/AgentPulse/internal/store"
)

// registration is where AgentPulse's hooks are found.
type registration struct {
	files    []string        // settings files that register at least one
	events   map[string]bool // events registered anywhere
	commands []string        // binaries they run, without repeats
	problems []error         // settings files that could not be read
}

// settingsFiles are the settings Claude Code reads for this directory.
func settingsFiles() ([]string, error) {
	user, err := userSettings()
	if err != nil {
		return nil, err
	}
	local, err := projectSettings()
	if err != nil {
		return nil, err
	}
	files := []string{user, filepath.Join(filepath.Dir(local), "settings.json"), local}
	// In the home directory the project's settings.json is the user's.
	return slices.Compact(files), nil
}

func findRegistration() (registration, error) {
	r := registration{events: map[string]bool{}}
	files, err := settingsFiles()
	if err != nil {
		return r, err
	}
	for _, file := range files {
		handlers, err := claude.RegisteredHandlers(file)
		if err != nil {
			r.problems = append(r.problems, err)
			continue
		}
		if len(handlers) > 0 {
			r.files = append(r.files, file)
		}
		for ev, commands := range handlers {
			r.events[ev] = true
			for _, c := range commands {
				if !slices.Contains(r.commands, c) {
					r.commands = append(r.commands, c)
				}
			}
		}
	}
	slices.Sort(r.commands)
	return r, nil
}

// missing lists the hook events that nothing registers.
func (r registration) missing() []string {
	var out []string
	for _, ev := range claude.HookEvents {
		if !r.events[ev] {
			out = append(out, ev)
		}
	}
	return out
}

func statusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Replay the spool and summarize what is recorded",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := openApp(cmd.Context())
			if err != nil {
				return err
			}
			defer a.db.Close()
			// A replay failure is reported, not fatal: status is how one finds out.
			replayed, replayErr := a.db.ReplaySpool(cmd.Context(), a.home, 0)
			stats, err := a.db.Stats(cmd.Context())
			if err != nil {
				return err
			}
			backlog, err := store.SpoolFiles(a.home)
			if err != nil {
				return err
			}
			reg, err := findRegistration()
			if err != nil {
				return err
			}

			path := filepath.Join(a.home, store.DBFile)
			var size int64
			for _, suffix := range []string{"", "-wal"} {
				if info, err := os.Stat(path + suffix); err == nil {
					size += info.Size()
				}
			}
			spool := fmt.Sprintf("%d files waiting", len(backlog))
			if replayed.Ingested > 0 {
				spool += fmt.Sprintf(", %d events replayed", replayed.Ingested)
			}
			if replayed.Rejected > 0 {
				spool += fmt.Sprintf(", %d lines rejected", replayed.Rejected)
			}
			if replayErr != nil {
				spool += ", replay failed: " + printable(replayErr.Error(), 100)
			}
			hooks := "not installed (run: agentpulse install claude)"
			if len(reg.files) > 0 {
				hooks = fmt.Sprintf("%d of %d events in %s", len(reg.events), len(claude.HookEvents), reg.files[0])
				for _, f := range reg.files[1:] {
					hooks += ", " + f
				}
			}
			return table(cmd.OutOrStdout(), [][]string{
				{"Database", path},
				{"Size", fmt.Sprintf("%.1f KB", float64(size)/1024)},
				{"Sessions", strconv.Itoa(stats.Sessions)},
				{"Events", strconv.Itoa(stats.Events)},
				{"Last event", timestamp(stats.LastEvent)},
				{"Spool", spool},
				{"Hooks", hooks},
			})
		},
	}
}
