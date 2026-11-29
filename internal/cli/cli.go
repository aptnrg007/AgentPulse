// Package cli holds the commands people run. The hook commands, which Claude
// Code runs, are dispatched before this package so that they cannot fail.
package cli

import (
	"fmt"

	"github.com/BurntSushi/toml"
	"github.com/spf13/cobra"

	"github.com/aptnrg007/AgentPulse/internal/config"
)

// Version is set at build time with -ldflags.
var Version = "dev"

// New returns the root command.
func New() *cobra.Command {
	root := &cobra.Command{
		Use:               "agentpulse",
		Short:             "Local-first observability for AI coding assistants",
		SilenceUsage:      true,
		CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true},
	}
	root.AddCommand(versionCmd(), configCmd(), installCmd(), uninstallCmd(), providersCmd(), policyCmd(),
		sessionsCmd(), eventsCmd(), statusCmd(), doctorCmd(), serveCmd(), securityCmd(), dataCmd())
	return root
}

func versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprintln(cmd.OutOrStdout(), "agentpulse", Version)
			return err
		},
	}
}

func configCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Inspect and change the configuration",
		Args:  cobra.NoArgs, // makes an unknown subcommand an error
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(
		configSetCmd(),
		&cobra.Command{
			Use:   "path",
			Short: "Print the path of config.toml",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				home, err := config.Home()
				if err != nil {
					return err
				}
				_, err = fmt.Fprintln(cmd.OutOrStdout(), config.Path(home))
				return err
			},
		},
		&cobra.Command{
			Use:   "show",
			Short: "Print the effective configuration",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				home, err := config.Home()
				if err != nil {
					return err
				}
				cfg, err := config.Load(home)
				if err != nil {
					return err
				}
				if err := toml.NewEncoder(cmd.OutOrStdout()).Encode(cfg); err != nil {
					return fmt.Errorf("encode config: %w", err)
				}
				return nil
			},
		},
	)
	return cmd
}
