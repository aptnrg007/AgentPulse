package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/aptnrg007/AgentPulse/internal/provider"
	"github.com/aptnrg007/AgentPulse/internal/provider/registry"
	"github.com/aptnrg007/AgentPulse/internal/store"
)

// registration is where AgentPulse's hooks are found for one provider.
type registration struct {
	provider provider.Provider
	files    []string        // settings files that register at least one
	events   map[string]bool // events registered anywhere
	commands []string        // binaries they run, without repeats
	problems []error         // settings files that could not be read
}

func findRegistration(p provider.Provider) (registration, error) {
	r := registration{provider: p, events: map[string]bool{}}
	files, err := p.SettingsFiles()
	if err != nil {
		return r, err
	}
	for _, file := range files {
		handlers, err := p.Registered(file)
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

// registrations are the providers that have hooks, or settings that could not
// be read. With none, it is the first provider's empty registration, so that
// there is something to say how to install.
func registrations() ([]registration, error) {
	var out []registration
	var first registration
	for i, p := range registry.All() {
		r, err := findRegistration(p)
		if err != nil {
			return nil, err
		}
		if i == 0 {
			first = r
		}
		if len(r.files) > 0 || len(r.problems) > 0 {
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		out = append(out, first)
	}
	return out, nil
}

// missing lists the hook events that nothing registers.
func (r registration) missing() []string {
	var out []string
	for _, ev := range r.provider.Events() {
		if !r.events[ev] {
			out = append(out, ev)
		}
	}
	return out
}

// hookRows are status's lines about installed hooks: one per provider, named
// only when there is more than one.
func hookRows(regs []registration) [][]string {
	var rows [][]string
	for _, r := range regs {
		label := "Hooks"
		if len(regs) > 1 {
			label += " (" + r.provider.Name() + ")"
		}
		hooks := "not installed (run: agentpulse install " + r.provider.Command() + ")"
		if len(r.files) > 0 {
			hooks = fmt.Sprintf("%d of %d events in %s", len(r.events), len(r.provider.Events()), strings.Join(r.files, ", "))
		}
		rows = append(rows, []string{label, hooks})
	}
	return rows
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
			regs, err := registrations()
			if err != nil {
				return err
			}

			inventory, err := inventoryRows(cmd.Context(), a.db)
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
			return table(cmd.OutOrStdout(), append([][]string{
				{"Database", path},
				{"Size", fmt.Sprintf("%.1f KB", float64(size)/1024)},
				{"Sessions", strconv.Itoa(stats.Sessions)},
				{"Events", strconv.Itoa(stats.Events)},
				{"Last event", timestamp(stats.LastEvent)},
				{"Prompts", promptStorage(a.cfg)},
				{"Spool", spool},
			}, append(hookRows(regs), inventory...)...))
		},
	}
}
