package cli

import (
	"strings"

	"github.com/spf13/cobra"

	"github.com/aptnrg007/AgentPulse/internal/provider"
	"github.com/aptnrg007/AgentPulse/internal/provider/registry"
)

func providers() []provider.Info {
	var out []provider.Info
	for _, p := range registry.All() {
		out = append(out, provider.Describe(p))
	}
	return out
}

func providersCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "providers",
		Short: "List the supported agents and what each one reports",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			all, out := providers(), cmd.OutOrStdout()
			if asJSON {
				return writeJSON(out, all)
			}
			// A column per agent, then the notes.
			header := []string{"Capability"}
			for _, p := range all {
				header = append(header, p.Name)
			}
			rows := [][]string{header}
			var notes [][]string
			for i, name := range provider.CapabilityNames {
				row := []string{label(name)}
				for _, p := range all {
					c := p.Capabilities[i]
					row = append(row, string(c.Support))
					if c.Note != "" {
						notes = append(notes, []string{p.Name, label(name), c.Note})
					}
				}
				rows = append(rows, row)
			}
			if err := table(out, rows); err != nil {
				return err
			}
			if _, err := out.Write([]byte("\n")); err != nil {
				return err
			}
			return table(out, notes)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return cmd
}

// label is a capability's name as prose.
func label(name string) string { return strings.ReplaceAll(name, "_", " ") }

// capabilityCheck is doctor's line about what an agent leaves out. It is not a
// problem to fix.
func capabilityCheck(p provider.Provider) provider.Check {
	missing := map[provider.Support][]string{}
	for _, c := range provider.Describe(p).Capabilities {
		missing[c.Support] = append(missing[c.Support], label(c.Name))
	}
	text := "capabilities:"
	for _, level := range []provider.Support{provider.No, provider.Partial} {
		if names := missing[level]; len(names) > 0 {
			prefix := " not reported: "
			if level == provider.Partial {
				prefix = " partly reported: "
			}
			if text != "capabilities:" {
				text += ";"
			}
			text += prefix + strings.Join(names, ", ")
		}
	}
	if text == "capabilities:" {
		text += " everything is reported"
	}
	return provider.Check{Text: text + " (see: agentpulse providers)"}
}
