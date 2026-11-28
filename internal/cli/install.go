package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/aptnrg007/AgentPulse/internal/provider/claude"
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

// userSettings and projectSettings are the files install can edit.
func userSettings() (string, error) {
	dir, err := claude.ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "settings.json"), nil
}

func projectSettings() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("find working directory: %w", err)
	}
	return filepath.Join(dir, ".claude", "settings.local.json"), nil
}

func installCmd() *cobra.Command {
	var withUsage bool
	cmd := providerCmd("install", "Register AgentPulse's hooks", func(path string) (settings.Change, error) {
		binary, err := executable()
		if err != nil {
			return settings.Change{}, err
		}
		endpoint := ""
		if withUsage {
			endpoint = claude.DefaultLogsEndpoint
		}
		return claude.PlanInstall(path, binary, endpoint)
	}, "installed in", "already installed in")

	claudeCmd := cmd.Commands()[0]
	claudeCmd.Flags().BoolVar(&withUsage, "usage", false, "also export token usage to `agentpulse serve`")
	run := claudeCmd.RunE
	claudeCmd.RunE = func(c *cobra.Command, args []string) error {
		if withUsage && c.Flags().Changed("project") {
			return errors.New("--usage needs the user settings: Claude Code ignores telemetry exporter variables in project files")
		}
		if err := run(c, args); err != nil {
			return err
		}
		if dryRun, err := c.Flags().GetBool("dry-run"); err != nil || dryRun {
			return err
		}
		// Create or upgrade the database now: a hook has too little time for
		// it on a slow machine.
		if a, err := openApp(c.Context()); err != nil {
			fmt.Fprintln(c.ErrOrStderr(), "warning: the database is not ready:", err)
		} else if err := a.db.Close(); err != nil {
			return fmt.Errorf("close database: %w", err)
		}
		if withUsage {
			_, err := fmt.Fprintln(c.OutOrStdout(), "Usage is recorded only while `agentpulse serve` runs. "+
				"Restart running Claude Code sessions to start sending it.")
			return err
		}
		return nil
	}
	return cmd
}

func uninstallCmd() *cobra.Command {
	return providerCmd("uninstall", "Remove AgentPulse's hooks", claude.PlanUninstall,
		"removed from", "nothing to remove from")
}

// providerCmd builds `<verb> claude [--project] [--dry-run]`.
func providerCmd(verb, short string, plan func(string) (settings.Change, error), done, nothing string) *cobra.Command {
	var project, dryRun bool
	claudeCmd := &cobra.Command{
		Use:   "claude",
		Short: short + " in Claude Code's settings",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			locate := userSettings
			if project {
				locate = projectSettings
			}
			path, err := locate()
			if err != nil {
				return err
			}
			change, err := plan(path)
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
	claudeCmd.Flags().BoolVar(&project, "project", false, "use ./.claude/settings.local.json instead of the user settings")
	claudeCmd.Flags().BoolVar(&dryRun, "dry-run", false, "show the change without making it")

	cmd := &cobra.Command{
		Use:   verb,
		Short: short,
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(claudeCmd)
	return cmd
}
