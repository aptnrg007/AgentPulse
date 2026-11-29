package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/aptnrg007/AgentPulse/internal/event"
	"github.com/aptnrg007/AgentPulse/internal/store"
)

// shortID is enough of a session ID to type back to `sessions show`.
func shortID(id string) string {
	_, rest, _ := strings.Cut(id, ":")
	if len(rest) > 8 {
		rest = rest[:8]
	}
	return printable(rest, 0)
}

// sessionLength runs from the start to the end, or to the latest event.
func sessionLength(s store.Session) string {
	if s.StartedAt.IsZero() {
		return "-"
	}
	end := s.EndedAt
	if end.IsZero() {
		end = s.LastEventAt
	}
	return duration(end.Sub(s.StartedAt))
}

func sessionsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sessions",
		Short: "Look at recorded sessions",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(sessionsListCmd(), sessionsShowCmd(), sessionsExportCmd(), sessionsDeleteCmd())
	return cmd
}

func sessionsListCmd() *cobra.Command {
	var project, since string
	var limit int
	var asJSONFlag bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List sessions, most recent first",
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
			filter := a.sessionFilter()
			filter.Project, filter.Since, filter.Limit = project, from, limit
			sessions, err := a.db.ListSessions(cmd.Context(), filter)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSONFlag {
				if sessions == nil {
					sessions = []store.Session{}
				}
				return writeJSON(out, sessions)
			}
			if len(sessions) == 0 {
				_, err = fmt.Fprintln(out, "no sessions")
				return err
			}
			rows := [][]string{{"STARTED", "DURATION", "PROJECT", "STATUS", "PROMPTS", "TOOLS", "ERRORS", "MODEL", "ID"}}
			for _, s := range sessions {
				rows = append(rows, []string{
					timestamp(s.StartedAt), sessionLength(s), orDash(printable(s.ProjectName, 30)), s.Status,
					strconv.Itoa(s.PromptCount), strconv.Itoa(s.ToolCount), strconv.Itoa(s.ErrorCount),
					orDash(printable(s.Model, 30)), shortID(s.ID),
				})
			}
			return table(out, rows)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "only this project (name, root path or ID)")
	cmd.Flags().StringVar(&since, "since", "", "only sessions active within, e.g. 36h or 7d")
	cmd.Flags().IntVar(&limit, "limit", 20, "most sessions to show, 0 for all")
	cmd.Flags().BoolVar(&asJSONFlag, "json", false, "print JSON")
	return cmd
}

func sessionsShowCmd() *cobra.Command {
	var asJSONFlag bool
	cmd := &cobra.Command{
		Use:   "show <id-or-prefix>",
		Short: "Show one session and its timeline",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := openApp(cmd.Context())
			if err != nil {
				return err
			}
			defer a.db.Close()
			session, err := a.db.GetSession(cmd.Context(), args[0], a.sessionFilter())
			if err != nil {
				return err
			}
			events, err := a.db.ListEvents(cmd.Context(), store.EventFilter{SessionID: session.ID})
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSONFlag {
				return writeJSON(out, struct {
					Session store.Session    `json:"session"`
					Events  []event.Envelope `json:"events"`
				}{session, events})
			}
			if err := header(out, session); err != nil {
				return err
			}
			return table(out, timeline(events))
		},
	}
	cmd.Flags().BoolVar(&asJSONFlag, "json", false, "print JSON")
	return cmd
}

func header(w io.Writer, s store.Session) error {
	ended := timestamp(s.EndedAt)
	if s.EndReason != "" {
		ended += " (" + printable(s.EndReason, 40) + ")"
	}
	project := orDash(printable(s.ProjectName, 0))
	if s.ProjectRoot != "" {
		project += "  " + printable(s.ProjectRoot, 0)
	}
	err := table(w, [][]string{
		{"Session", printable(s.ID, 0)},
		{"Project", project},
		{"Status", s.Status},
		{"Model", orDash(modelLabel(s.Model))},
		{"Started", timestamp(s.StartedAt)},
		{"Ended", ended},
		{"Duration", sessionLength(s)},
		{"Counts", fmt.Sprintf("%d prompts, %d tools, %d errors", s.PromptCount, s.ToolCount, s.ErrorCount)},
	})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w)
	return err
}

// modelLabel names a model and, if it is recognised, its maker.
func modelLabel(name string) string {
	label := printable(name, 0)
	if vendor := event.Vendor(name); vendor != "" {
		label += " (" + vendor + ")"
	}
	return label
}

// timeline renders a session's timeline as table rows.
func timeline(events []event.Envelope) [][]string {
	var rows [][]string
	for _, r := range event.Timeline(events) {
		e := r.Event
		kind := string(e.Kind)
		if r.Injected {
			kind += " (injected)"
		}
		if r.Nested {
			kind = "  " + kind
		}
		tool, detail, took := "", r.Detail, ""
		switch {
		case e.Tool != nil:
			tool = e.Tool.Name
		case e.Kind == event.AgentStarted || e.Kind == event.AgentStopped:
			tool, detail = r.Detail, ""
		case e.Kind == event.PromptSubmitted:
			detail = "" // too long for a column, and rarely captured
		}
		if r.DurationMS != nil {
			took = duration(time.Duration(*r.DurationMS) * time.Millisecond)
		}
		rows = append(rows, []string{
			e.Time.In(zone).Format("15:04:05"), printable(kind, 0), printable(tool, 30),
			printable(detail, 80), printable(r.Status, 40), took,
		})
	}
	return rows
}

func sessionsExportCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "export <id-or-prefix>",
		Short: "Write a session's events as JSON Lines",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			a, err := openApp(cmd.Context())
			if err != nil {
				return err
			}
			defer a.db.Close()
			session, err := a.db.GetSession(cmd.Context(), args[0], a.sessionFilter())
			if err != nil {
				return err
			}
			lines, err := a.db.ExportSession(cmd.Context(), session.ID)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if output != "" {
				// Private, and never over an existing file.
				f, err := os.OpenFile(output, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
				if err != nil {
					return fmt.Errorf("create export: %w", err)
				}
				defer func() { err = errors.Join(err, f.Close()) }()
				out = f
			}
			for _, line := range lines {
				if _, err := fmt.Fprintf(out, "%s\n", line); err != nil {
					return fmt.Errorf("write export: %w", err)
				}
			}
			if output != "" {
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "wrote %d events to %s\n", len(lines), output)
			}
			return err
		},
	}
	cmd.Flags().StringVarP(&output, "output", "o", "", "write to this new file instead of standard output")
	return cmd
}
