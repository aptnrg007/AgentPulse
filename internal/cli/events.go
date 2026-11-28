package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/aptnrg007/AgentPulse/internal/event"
	"github.com/aptnrg007/AgentPulse/internal/store"
)

func eventsCmd() *cobra.Command {
	var session, kind, since string
	var limit int
	var asJSONFlag bool
	list := &cobra.Command{
		Use:   "list",
		Short: "List events, oldest first",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			from, err := parseSince(since)
			if err != nil {
				return err
			}
			a, err := openApp(cmd.Context())
			if err != nil {
				return err
			}
			defer a.db.Close()
			filter := store.EventFilter{Kind: event.Kind(kind), Since: from, Limit: limit}
			if session != "" {
				found, err := a.db.GetSession(cmd.Context(), session, a.sessionFilter())
				if err != nil {
					return err
				}
				filter.SessionID = found.ID
			}
			events, err := a.db.ListEvents(cmd.Context(), filter)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSONFlag {
				if events == nil {
					events = []event.Envelope{}
				}
				return writeJSON(out, events)
			}
			if len(events) == 0 {
				_, err = fmt.Fprintln(out, "no events")
				return err
			}
			rows := [][]string{{"TIME", "SESSION", "KIND", "TOOL", "TARGET"}}
			for _, e := range events {
				tool, target := "", ""
				if e.Tool != nil {
					tool, target = e.Tool.Name, string(e.Tool.Target)
				}
				rows = append(rows, []string{timestamp(e.Time), shortID(e.SessionID), string(e.Kind),
					printable(tool, 30), printable(target, 80)})
			}
			return table(out, rows)
		},
	}
	list.Flags().StringVar(&session, "session", "", "only this session (ID or prefix)")
	list.Flags().StringVar(&kind, "kind", "", "only this kind, e.g. tool.failed")
	list.Flags().StringVar(&since, "since", "", "only events within, e.g. 36h or 7d")
	list.Flags().IntVar(&limit, "limit", 50, "most events to show (the latest), 0 for all")
	list.Flags().BoolVar(&asJSONFlag, "json", false, "print JSON")

	cmd := &cobra.Command{
		Use:   "events",
		Short: "Look at recorded events",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(list)
	return cmd
}
