package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/aptnrg007/AgentPulse/internal/event"
	"github.com/aptnrg007/AgentPulse/internal/provider"
	"github.com/aptnrg007/AgentPulse/internal/provider/registry"
	"github.com/aptnrg007/AgentPulse/internal/store"
)

// shortID is enough of a session ID to type back to `sessions show`.
func shortID(id string) string {
	_, rest, _ := strings.Cut(id, ":")
	n := 8
	// A version 7 UUID, as Codex uses, begins with the time: eight characters
	// are the same for a minute. Thirteen are the whole timestamp.
	if len(rest) == 36 && rest[8] == '-' && rest[13] == '-' && rest[14] == '7' {
		n = 13
	}
	if len(rest) > n {
		rest = rest[:n]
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
	var project, since, agent string
	var limit int
	var asJSONFlag, all bool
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
			filter.HideEmpty = !all
			if agent != "" {
				if filter.Provider, err = providerID(agent); err != nil {
					return err
				}
			}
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
			return table(out, sessionRows(sessions))
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "only this project (name, root path or ID)")
	cmd.Flags().StringVar(&since, "since", "", "only sessions active within, e.g. 36h or 7d")
	cmd.Flags().IntVar(&limit, "limit", 20, "most sessions to show, 0 for all")
	cmd.Flags().StringVar(&agent, "provider", "", "only this agent, e.g. claude or codex")
	cmd.Flags().BoolVar(&asJSONFlag, "json", false, "print JSON")
	cmd.Flags().BoolVar(&all, "all", false, "also sessions in which nothing happened")
	return cmd
}

// sessionRows lays sessions out, naming the agent when there is more than one.
func sessionRows(sessions []store.Session) [][]string {
	mixed := slices.ContainsFunc(sessions, func(s store.Session) bool { return s.Provider != sessions[0].Provider })
	header := []string{"STARTED", "DURATION", "PROJECT", "STATUS", "PROMPTS", "TOOLS", "ERRORS", "MODEL", "ID"}
	if mixed {
		header = append([]string{"AGENT"}, header...)
	}
	rows := [][]string{header}
	for _, s := range sessions {
		errorCount := strconv.Itoa(s.ErrorCount)
		if !reportsOutcomes(s.Provider) {
			errorCount = "-" // not reported, which is not none
		}
		row := []string{
			timestamp(s.StartedAt), sessionLength(s), orDash(printable(s.ProjectName, 30)), s.Status,
			strconv.Itoa(s.PromptCount), strconv.Itoa(s.ToolCount), errorCount,
			orDash(printable(s.Model, 30)), shortID(s.ID),
		}
		if mixed {
			row = append([]string{printable(s.Provider, 20)}, row...)
		}
		rows = append(rows, row)
	}
	return rows
}

// providerID accepts an agent's command name or ID.
func providerID(name string) (string, error) {
	for _, p := range registry.All() {
		if name == p.Command() || name == p.ID() {
			return p.ID(), nil
		}
	}
	return "", fmt.Errorf("unknown agent %q: see agentpulse providers", name)
}

// reportsOutcomes reports whether an agent says if a tool succeeded. An agent
// this build does not know is taken to.
func reportsOutcomes(id string) bool {
	for _, p := range registry.All() {
		if p.ID() != id {
			continue
		}
		return !slices.ContainsFunc(p.Capabilities(""), func(c provider.Capability) bool {
			return c.Name == provider.ToolOutcomes && c.Support == provider.No
		})
	}
	return true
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
		{"Counts", counts(s)},
	})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w)
	return err
}

// counts is a session's totals, saying so when failures are not reported.
func counts(s store.Session) string {
	errorCount := fmt.Sprintf("%d errors", s.ErrorCount)
	if !reportsOutcomes(s.Provider) {
		errorCount = "errors not reported"
	}
	return fmt.Sprintf("%d prompts, %d tools, %s", s.PromptCount, s.ToolCount, errorCount)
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
