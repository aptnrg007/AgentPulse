package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/aptnrg007/AgentPulse/internal/provider"
	"github.com/aptnrg007/AgentPulse/internal/provider/registry"
	"github.com/aptnrg007/AgentPulse/internal/settings"
)

// executable is replaced in tests, where the binary has another name.
var executable = func() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("find this binary: %w", err)
	}
	return filepath.EvalSymlinks(path)
}

func installCmd() *cobra.Command {
	cmd := verbCmd("install", "Register AgentPulse's hooks")
	for _, p := range registry.All() {
		var withUsage bool
		sub := providerCmd(p, "Register AgentPulse's hooks", func(path string, project bool) (settings.Change, error) {
			binary, err := executable()
			if err != nil {
				return settings.Change{}, err
			}
			return p.PlanInstall(path, provider.InstallOptions{Binary: binary, Project: project, Usage: withUsage})
		}, "installed in", "already installed in")

		usage, hasUsage := p.(provider.UsageSetup)
		if hasUsage {
			sub.Flags().BoolVar(&withUsage, "usage", false, "also export token usage to `agentpulse serve`")
		}
		run := sub.RunE
		sub.RunE = func(c *cobra.Command, args []string) error {
			if err := run(c, args); err != nil {
				return err
			}
			if dryRun, err := c.Flags().GetBool("dry-run"); err != nil || dryRun {
				return err
			}
			// Create or upgrade the database now: a hook has too little time
			// for it on a slow machine.
			if a, err := openApp(c.Context()); err != nil {
				fmt.Fprintln(c.ErrOrStderr(), "warning: the database is not ready:", err)
			} else if err := a.db.Close(); err != nil {
				return fmt.Errorf("close database: %w", err)
			}
			if withUsage && hasUsage {
				_, err := fmt.Fprintln(c.OutOrStdout(), usage.UsageNote())
				return err
			}
			return nil
		}
		cmd.AddCommand(sub)
	}
	return cmd
}

func uninstallCmd() *cobra.Command {
	cmd := verbCmd("uninstall", "Remove AgentPulse's hooks")
	for _, p := range registry.All() {
		cmd.AddCommand(providerCmd(p, "Remove AgentPulse's hooks",
			func(path string, _ bool) (settings.Change, error) { return p.PlanUninstall(path) },
			"removed from", "nothing to remove from"))
	}
	return cmd
}

func verbCmd(verb, short string) *cobra.Command {
	return &cobra.Command{
		Use:   verb,
		Short: short,
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
}

// providerCmd builds `<verb> <provider> [--project] [--dry-run]`.
func providerCmd(p provider.Provider, short string, plan func(path string, project bool) (settings.Change, error),
	done, nothing string) *cobra.Command {
	var project, dryRun bool
	cmd := &cobra.Command{
		Use:   p.Command(),
		Short: short + " in " + p.Name() + "'s settings",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, err := p.SettingsFile(project)
			if err != nil {
				return err
			}
			change, err := plan(path, project)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if change.Empty() {
				_, err = fmt.Fprintln(out, nothing, path)
				return err
			}
			if dryRun {
				if change.Deletes {
					_, err = fmt.Fprintln(out, "would delete", path)
					return err
				}
				_, err = fmt.Fprint(out, settings.UnifiedDiff(path, change.Before, change.After))
				return err
			}
			backup, err := change.Apply()
			if err != nil {
				return err
			}
			if backup != "" {
				if _, err := fmt.Fprintln(out, "backup:", backup); err != nil {
					return err
				}
			}
			_, err = fmt.Fprintln(out, done, path)
			return err
		},
	}

	cmd.Flags().BoolVar(&project, "project", false, "use the project's settings in this directory instead of the user settings")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show the change without making it")
	return cmd
}
