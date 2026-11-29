package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/aptnrg007/AgentPulse/internal/config"
	"github.com/aptnrg007/AgentPulse/internal/provider"
	"github.com/aptnrg007/AgentPulse/internal/provider/registry"
	"github.com/aptnrg007/AgentPulse/internal/store"
)

// hostName is replaced in tests.
var hostName = os.Hostname

// target is a provider's settings file.
type target struct {
	provider provider.Provider
	path     string
}

// remember brings the record of this machine and its hooks up to date with the
// settings files that were just edited. It only warns on failure: the hooks are
// in place either way.
func remember(cmd *cobra.Command, targets []target) {
	if err := saveInventory(cmd.Context(), targets); err != nil {
		fmt.Fprintln(cmd.ErrOrStderr(), "warning: what is installed was not recorded:", err)
	}
}

// saveInventory also creates or upgrades the database after an install: a hook
// has too little time for that on a slow machine.
func saveInventory(ctx context.Context, targets []target) error {
	registered := make([]map[string][]string, len(targets))
	any := false
	for i, t := range targets {
		handlers, err := t.provider.Registered(t.path)
		if err != nil {
			return err
		}
		registered[i], any = handlers, any || len(handlers) > 0
	}
	// Uninstalling where nothing was ever recorded creates nothing.
	if !any {
		home, err := config.Home()
		if err != nil {
			return err
		}
		if _, err := os.Stat(filepath.Join(home, store.DBFile)); errors.Is(err, fs.ErrNotExist) {
			return nil
		}
	}

	a, err := openApp(ctx)
	if err != nil {
		return err
	}
	defer a.db.Close()
	host, err := hostName()
	if err != nil {
		return fmt.Errorf("read host name: %w", err)
	}
	at := now()
	if err := a.db.SaveWorkstation(ctx, store.Workstation{
		Hostname: host, OS: runtime.GOOS, Arch: runtime.GOARCH, UpdatedAt: at,
	}); err != nil {
		return err
	}
	for i, t := range targets {
		// The record is by absolute path: a project's file is found from anywhere.
		path, err := filepath.Abs(t.path)
		if err != nil {
			return fmt.Errorf("resolve %s: %w", t.path, err)
		}
		if len(registered[i]) == 0 {
			if err := a.db.DeleteInstallation(ctx, t.provider.ID(), path); err != nil {
				return err
			}
			continue
		}
		var binaries []string
		for _, commands := range registered[i] {
			binaries = append(binaries, commands...)
		}
		slices.Sort(binaries)
		if err := a.db.SaveInstallation(ctx, store.Installation{
			Provider: t.provider.ID(), SettingsFile: path, Binary: strings.Join(slices.Compact(binaries), ", "),
			Events: slices.Sorted(maps.Keys(registered[i])), AgentVersion: t.provider.AgentVersion(ctx), UpdatedAt: at,
		}); err != nil {
			return err
		}
	}
	return nil
}

// inventoryRows are status's lines about the record, if there is one.
func inventoryRows(ctx context.Context, db *store.Store) ([][]string, error) {
	var rows [][]string
	w, err := db.Workstation(ctx)
	if err != nil {
		return nil, err
	}
	if w != nil {
		rows = append(rows, []string{"Workstation", fmt.Sprintf("%s (%s/%s)", printable(w.Hostname, 80), w.OS, w.Arch)})
	}
	installations, err := db.Installations(ctx)
	if err != nil {
		return nil, err
	}
	for _, i := range installations {
		agent := i.Provider
		all := registry.All()
		if n := slices.IndexFunc(all, func(p provider.Provider) bool { return p.ID() == i.Provider }); n >= 0 {
			agent = all[n].Name()
		}
		if i.AgentVersion != "" {
			agent += " " + i.AgentVersion
		}
		rows = append(rows, []string{"Installed", fmt.Sprintf("%s: %d events in %s since %s",
			agent, len(i.Events), printable(i.SettingsFile, 0), timestamp(i.InstalledAt))})
	}
	return rows, nil
}
