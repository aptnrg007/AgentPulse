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
		Short: "Choose what happens to a prompt that contains a secret",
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
			Use:       "set prompts skip|warn|block",
			Short:     "Set it. skip records only; warn and block apply to the next prompt",
			Args:      cobra.ExactArgs(2),
			ValidArgs: []string{"prompts"},
			RunE: func(cmd *cobra.Command, args []string) error {
				if args[0] != "prompts" {
					return fmt.Errorf("there is a policy for prompts only, not %q", args[0])
				}
				home, err := config.Home()
				if err != nil {
					return err
				}
				p := policy.Policy{Prompts: policy.Mode(args[1])}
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
	if _, err := fmt.Fprintf(out, "Prompts containing a secret: %s (%s)\n", p.Prompts, meanings[p.Prompts]); err != nil {
		return err
	}
	if p.Prompts == policy.Skip {
		return nil
	}
	for _, a := range registry.All() {
		line := "applies to " + a.Name()
		if _, ok := a.(provider.PromptEnforcer); !ok {
			line = "does not apply to " + a.Name() + ": it is only observed"
		}
		if _, err := fmt.Fprintln(out, line); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintln(out, "It is pattern matching: some secrets are not recognised. "+
		"If AgentPulse fails or is too slow, the prompt goes through.")
	return err
}
