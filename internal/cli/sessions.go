package cli

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/aptnrg007/AgentPulse/internal/event"
	"github.com/aptnrg007/AgentPulse/internal/store"
)

// sessionJSON is a session in --json output. Unknown values are omitted.
type sessionJSON struct {
	ID             string     `json:"id"`
	Provider       string     `json:"provider"`
	Project        string     `json:"project,omitempty"`
	ProjectRoot    string     `json:"project_root,omitempty"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	EndedAt        *time.Time `json:"ended_at,omitempty"`
	LastEventAt    time.Time  `json:"last_event_at"`
	EndReason      string     `json:"end_reason,omitempty"`
	Status         string     `json:"status"`
	Model          string     `json:"model,omitempty"`
	Cwd            string     `json:"cwd,omitempty"`
	TranscriptPath string     `json:"transcript_path,omitempty"`
	Prompts        int        `json:"prompts"`
	Tools          int        `json:"tools"`
	Errors         int        `json:"errors"`
}

func asJSON(s store.Session) sessionJSON {
	at := func(t time.Time) *time.Time {
		if t.IsZero() {
			return nil
		}
		return &t
	}
	return sessionJSON{
		ID: s.ID, Provider: s.Provider, Project: s.ProjectName, ProjectRoot: s.ProjectRoot,
		StartedAt: at(s.StartedAt), EndedAt: at(s.EndedAt), LastEventAt: s.LastEventAt,
		EndReason: s.EndReason, Status: s.Status, Model: s.Model, Cwd: s.Cwd,
		TranscriptPath: s.TranscriptPath, Prompts: s.PromptCount, Tools: s.ToolCount, Errors: s.ErrorCount,
	}
}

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
	cmd.AddCommand(sessionsListCmd(), sessionsShowCmd())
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
				list := make([]sessionJSON, len(sessions))
				for i, s := range sessions {
					list[i] = asJSON(s)
				}
				return writeJSON(out, list)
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
					Session sessionJSON      `json:"session"`
					Events  []event.Envelope `json:"events"`
				}{asJSON(session), events})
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
		{"Model", orDash(printable(s.Model, 0))},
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

// timeline lays out a session's events. Subagents run alongside the main
// thread, so each one's events are gathered under its start and indented.
func timeline(events []event.Envelope) [][]string {
	finished := map[event.NullString]bool{} // tool calls with a result
	rejected := map[event.NullString]bool{}
	agents := map[event.NullString][]event.Envelope{}
	started := map[event.NullString]time.Time{}
	for _, e := range events {
		switch e.Kind {
		case event.ToolCompleted, event.ToolFailed, event.PermissionDenied:
			finished[e.Correlation.ToolUseID] = true
		case event.AgentStarted:
			started[e.Correlation.AgentID] = e.Time
		case event.PermissionDecided:
			if e.ProviderData["decision"] == "reject" {
				rejected[e.Correlation.ToolUseID] = true
			}
		}
		if id := e.Correlation.AgentID; id != "" && !phantom(e) && !routine(e) {
			agents[id] = append(agents[id], e)
		}
	}

	var rows [][]string
	row := func(e event.Envelope, indent bool) {
		kind := string(e.Kind)
		var tool, target, status, took string
		if t := e.Tool; t != nil {
			tool, target = t.Name, string(t.Target)
		}
		if o := e.Outcome; o != nil {
			status = string(o.Status)
			if o.Error != "" {
				status += ": " + string(o.Error)
			}
			// An Agent call returns as soon as the subagent is launched.
			if o.DurationMS != nil && (e.Tool == nil || e.Tool.Category != event.Agent) {
				took = duration(time.Duration(*o.DurationMS) * time.Millisecond)
			}
		}
		switch e.Kind {
		case event.ToolStarted:
			switch {
			case finished[e.Correlation.ToolUseID]:
			case rejected[e.Correlation.ToolUseID]:
				status = "rejected"
			default:
				status = "no result"
			}
		case event.PermissionDecided:
			decision, _ := e.ProviderData["decision"].(string)
			source, _ := e.ProviderData["decision_source"].(string)
			status = strings.TrimSpace(decision + " " + source)
		case event.PromptSubmitted:
			if injected, _ := e.ProviderData["injected"].(bool); injected {
				kind += " (injected)"
			}
		case event.AgentStarted, event.AgentStopped:
			tool = string(e.Correlation.AgentType)
			if from, ok := started[e.Correlation.AgentID]; ok && e.Kind == event.AgentStopped {
				took = duration(e.Time.Sub(from))
			}
		case event.ContextCompacted:
			phase, _ := e.ProviderData["phase"].(string)
			target = phase
		case event.Notification:
			target, _ = e.ProviderData["notification_type"].(string)
		case event.ProviderUnknown:
			target, _ = e.ProviderData["hook_event_name"].(string)
		}
		if indent {
			kind = "  " + kind
		}
		rows = append(rows, []string{
			e.Time.Local().Format("15:04:05"), printable(kind, 0), printable(tool, 30),
			printable(target, 80), printable(status, 40), took,
		})
	}

	shown := map[event.NullString]bool{}
	for _, e := range events {
		if phantom(e) || routine(e) {
			continue
		}
		id := e.Correlation.AgentID
		if id == "" {
			row(e, false)
			continue
		}
		if shown[id] {
			continue
		}
		shown[id] = true
		for _, a := range agents[id] {
			row(a, a.Kind != event.AgentStarted)
		}
	}
	return rows
}

// routine reports an automatic accept, which every tool call has.
func routine(e event.Envelope) bool {
	return e.Kind == event.PermissionDecided && e.ProviderData["decision"] == "accept" &&
		e.ProviderData["decision_source"] == "config"
}

// phantom reports a SubagentStop that belongs to no started subagent: Claude
// Code sends them for its own background requests.
func phantom(e event.Envelope) bool {
	return e.Kind == event.AgentStopped && e.Correlation.AgentType == ""
}
