package cli

import (
	"errors"
	"fmt"
	"io"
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

// planInstall plans registering p in the file at path.
func planInstall(p provider.Provider, path string, opts provider.InstallOptions) (settings.Change, error) {
	binary, err := executable()
	if err != nil {
		return settings.Change{}, err
	}
	opts.Binary = binary
	return p.PlanInstall(path, opts)
}

// applyChange makes a planned change and says what happened, or with dryRun
// only shows it.
func applyChange(out io.Writer, path string, change settings.Change, dryRun bool, done, nothing string) error {
	if change.Empty() {
		_, err := fmt.Fprintln(out, nothing, path)
		return err
	}
	if dryRun {
		if change.Deletes {
			_, err := fmt.Fprintln(out, "would delete", path)
			return err
		}
		_, err := fmt.Fprint(out, settings.UnifiedDiff(path, change.Before, change.After))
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
}

func installCmd() *cobra.Command {
	var dryRun, noUsage bool
	cmd := &cobra.Command{
		Use:   "install",
		Short: "Register AgentPulse's hooks with every agent found",
		Long: "Register AgentPulse's hooks in the user settings of every supported agent\n" +
			"found on this machine. Name an agent to do only that one.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return installAll(cmd, dryRun, !noUsage) },
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show the changes without making them")
	cmd.Flags().BoolVar(&noUsage, "no-usage", false, "do not set up the export of token usage")

	for _, p := range registry.All() {
		var withUsage bool
		sub := providerCmd(p, "Register AgentPulse's hooks", func(path string, project bool) (settings.Change, error) {
			return planInstall(p, path, provider.InstallOptions{Project: project, Usage: withUsage})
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
			if withUsage && hasUsage {
				if _, err := fmt.Fprintln(c.OutOrStdout(), usage.UsageNote()); err != nil {
					return err
				}
			}
			if next, ok := p.(provider.PostInstall); ok {
				if _, err := fmt.Fprintln(c.OutOrStdout(), next.AfterInstall()); err != nil {
					return err
				}
			}
			return notePromptStorage(c.OutOrStdout())
		}
		cmd.AddCommand(sub)
	}
	return cmd
}

// installAll registers every agent that is present, in its user settings. One
// that fails does not stop the others.
func installAll(cmd *cobra.Command, dryRun, withUsage bool) error {
	out := cmd.OutOrStdout()
	var notes []string
	var failures []error
	var done []target
	present := 0
	for _, p := range registry.All() {
		if !p.Present() {
			if _, err := fmt.Fprintf(out, "%s: not found on this machine, skipped\n", p.Name()); err != nil {
				return err
			}
			continue
		}
		present++
		path, note, err := installOne(out, p, dryRun, withUsage)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", p.Name(), err))
			continue
		}
		done = append(done, target{p, path})
		if note != "" {
			notes = append(notes, p.Name()+": "+note)
		}
		if next, ok := p.(provider.PostInstall); ok {
			notes = append(notes, p.Name()+": "+next.AfterInstall())
		}
	}
	if present == 0 {
		return errors.New("no supported agent was found; to register one anyway, run: agentpulse install <agent>")
	}
	if !dryRun {
		remember(cmd, done)
		for _, note := range notes {
			if _, err := fmt.Fprintln(out, note); err != nil {
				return err
			}
		}
		if err := notePromptStorage(out); err != nil {
			return err
		}
	}
	return errors.Join(failures...)
}

// installOne registers one agent. It returns the file it edited and what the
// user still has to know.
func installOne(out io.Writer, p provider.Provider, dryRun, withUsage bool) (path, note string, err error) {
	if _, err := fmt.Fprintf(out, "%s:\n", p.Name()); err != nil {
		return "", "", err
	}
	path, err = p.SettingsFile(false)
	if err != nil {
		return "", "", err
	}
	usage, hasUsage := p.(provider.UsageSetup)
	withUsage = withUsage && hasUsage
	change, err := planInstall(p, path, provider.InstallOptions{Usage: withUsage})
	if err != nil && withUsage {
		// Telemetry that is already set up elsewhere must not cost the hooks.
		why := err
		withUsage = false
		if change, err = planInstall(p, path, provider.InstallOptions{}); err == nil {
			if _, err := fmt.Fprintln(out, "usage not set up:", why); err != nil {
				return "", "", err
			}
		}
	}
	if err != nil {
		return "", "", err
	}
	if err := applyChange(out, path, change, dryRun, "installed in", "already installed in"); err != nil {
		return "", "", err
	}
	if withUsage {
		return path, usage.UsageNote(), nil
	}
	return path, "", nil
}

func uninstallCmd() *cobra.Command {
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "uninstall",
		Short: "Remove AgentPulse's hooks from every agent",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return uninstallAll(cmd, dryRun) },
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show the changes without making them")
	for _, p := range registry.All() {
		cmd.AddCommand(providerCmd(p, "Remove AgentPulse's hooks",
			func(path string, _ bool) (settings.Change, error) { return p.PlanUninstall(path) },
			"removed from", "nothing to remove from"))
	}
	return cmd
}

// uninstallAll removes the hooks from every agent's user settings, whether or
// not the agent is still there, and points out any that remain elsewhere.
func uninstallAll(cmd *cobra.Command, dryRun bool) error {
	out := cmd.OutOrStdout()
	var failures []error
	var done []target
	for _, p := range registry.All() {
		path, err := p.SettingsFile(false)
		var change settings.Change
		if err == nil {
			change, err = p.PlanUninstall(path)
		}
		if err == nil {
			if _, err := fmt.Fprintf(out, "%s:\n", p.Name()); err != nil {
				return err
			}
			err = applyChange(out, path, change, dryRun, "removed from", "nothing to remove from")
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", p.Name(), err))
			continue
		}
		done = append(done, target{p, path})
		reg, err := findRegistration(p)
		if err != nil {
			return err
		}
		for _, file := range reg.files {
			if file != path {
				if _, err := fmt.Fprintf(out, "still installed in %s (run there: agentpulse uninstall %s --project)\n",
					file, p.Command()); err != nil {
					return err
				}
			}
		}
	}
	if !dryRun {
		remember(cmd, done)
	}
	return errors.Join(failures...)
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
			if err := applyChange(cmd.OutOrStdout(), path, change, dryRun, done, nothing); err != nil {
				return err
			}
			if !dryRun {
				remember(cmd, []target{{p, path}})
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&project, "project", false, "use the project's settings in this directory instead of the user settings")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show the change without making it")
	return cmd
}
