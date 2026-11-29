package cli

import (
	"fmt"
	"io"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/aptnrg007/AgentPulse/internal/config"
)

// promptStorage says whether prompt text is being stored, for status and
// install: an upgrade must not start storing it silently.
func promptStorage(cfg config.Config) string {
	if cfg.Capture.Prompts {
		return "stored, with secrets redacted (agentpulse config set capture.prompts false to stop)"
	}
	return "not stored"
}

// notePromptStorage tells the user after install what happens to prompts.
func notePromptStorage(out io.Writer) error {
	home, err := config.Home()
	if err != nil {
		return err
	}
	// On error this is what the hook uses too, which stores no content.
	cfg, _ := config.Load(home)
	_, err = fmt.Fprintln(out, "Prompts:", promptStorage(cfg))
	return err
}

// configSetCmd changes the settings that can be changed without editing
// config.toml by hand: so far, whether prompts are stored.
func configSetCmd() *cobra.Command {
	return &cobra.Command{
		Use:       "set capture.prompts true|false",
		Short:     "Choose whether prompt text is stored",
		Args:      cobra.ExactArgs(2),
		ValidArgs: []string{"capture.prompts"},
		RunE: func(cmd *cobra.Command, args []string) error {
			if args[0] != "capture.prompts" {
				return fmt.Errorf("only capture.prompts can be set this way; edit config.toml for %q", args[0])
			}
			on, err := strconv.ParseBool(args[1])
			if err != nil {
				return fmt.Errorf("the value must be true or false, not %q", args[1])
			}
			home, err := config.Home()
			if err != nil {
				return err
			}
			if err := config.SetCapturePrompts(home, on); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if err := notePromptStorage(out); err != nil {
				return err
			}
			if !on {
				_, err = fmt.Fprintln(out, "Prompts already stored are kept; `agentpulse data clear` removes everything recorded.")
			}
			return err
		},
	}
}
