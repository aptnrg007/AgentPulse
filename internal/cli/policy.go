package cli

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/aptnrg007/AgentPulse/internal/config"
	"github.com/aptnrg007/AgentPulse/internal/policy"
	"github.com/aptnrg007/AgentPulse/internal/provider"
	"github.com/aptnrg007/AgentPulse/internal/provider/registry"
)

func policyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "policy",
		Short: "Choose what AgentPulse says or does inside an agent",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:   "show",
			Short: "Print the policy and which agents can apply it",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				home, err := config.Home()
				if err != nil {
					return err
				}
				p, err := policy.Load(home)
				if err != nil {
					return err
				}
				return describePolicy(cmd.OutOrStdout(), p)
			},
		},
		&cobra.Command{
			Use:       "set prompts skip|warn|block, or set notices on|off",
			Short:     "Set one of them. Both apply from the next event",
			Args:      cobra.ExactArgs(2),
			ValidArgs: []string{"prompts", "notices"},
			RunE: func(cmd *cobra.Command, args []string) error {
				home, err := config.Home()
				if err != nil {
					return err
				}
				// A broken file is replaced, with the other setting off.
				p, err := policy.Load(home)
				if err != nil {
					fmt.Fprintln(cmd.ErrOrStderr(), "warning: replacing a policy file that could not be read:", err)
				}
				switch {
				case args[0] == "prompts":
					p.Prompts = policy.Mode(args[1])
				case args[0] == "notices" && (args[1] == "on" || args[1] == "off"):
					p.Notices = args[1] == "on"
				case args[0] == "notices":
					return fmt.Errorf("notices is on or off, not %q", args[1])
				default:
					return fmt.Errorf("there is a policy for prompts and notices, not %q", args[0])
				}
				if err := policy.Save(home, p); err != nil {
					return err
				}
				return describePolicy(cmd.OutOrStdout(), p)
			},
		},
	)
	return cmd
}

var meanings = map[policy.Mode]string{
	policy.Skip:  "nothing is stopped; findings are still recorded",
	policy.Warn:  "the prompt is sent, with a warning",
	policy.Block: "the prompt is rejected before the model sees it",
}

func describePolicy(out io.Writer, p policy.Policy) error {
	notices := "off"
	if p.Notices {
		notices = "on (a message in the agent for high and critical findings; nothing is stopped)"
	}
	if _, err := fmt.Fprintf(out, "Prompts containing a secret: %s (%s)\nNotices: %s\n",
		p.Prompts, meanings[p.Prompts], notices); err != nil {
		return err
	}
	if p.Prompts == policy.Skip && !p.Notices {
		return nil
	}
	for _, a := range registry.All() {
		_, enforces := a.(provider.PromptEnforcer)
		line := "applies to " + a.Name()
		if !enforces {
			line = "does not apply to " + a.Name() + ": it is only observed"
		}
		if _, err := fmt.Fprintln(out, line); err != nil {
			return err
		}
	}
	if p.Prompts == policy.Skip {
		return nil
	}
	_, err := fmt.Fprintln(out, "It is pattern matching: some secrets are not recognised. "+
		"If AgentPulse fails or is too slow, the prompt goes through.")
	return err
}
