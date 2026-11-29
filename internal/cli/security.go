package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/aptnrg007/AgentPulse/internal/event"
	"github.com/aptnrg007/AgentPulse/internal/privacy"
	"github.com/aptnrg007/AgentPulse/internal/provider/registry"
	"github.com/aptnrg007/AgentPulse/internal/security"
	"github.com/aptnrg007/AgentPulse/internal/store"
)

const (
	scanBatch = 500
	// shortFinding is enough of a finding's ID to type back.
	shortFinding = 12
)

type scanResult struct {
	events, added, truncated int
}

// scan runs the rules over stored events. Findings already stored keep their
// status.
func scan(ctx context.Context, a *app, engine *security.Engine, c security.Context) (scanResult, error) {
	var result scanResult
	cut := map[event.NullString]bool{}
	for seq := int64(0); ; {
		batch, err := a.db.EventsAfter(ctx, seq, scanBatch)
		if err != nil {
			return result, err
		}
		if len(batch) == 0 {
			result.truncated = len(cut)
			return result, nil
		}
		for _, row := range batch {
			seq = row.Seq
			var e event.Envelope
			if err := json.Unmarshal(row.Event, &e); err != nil {
				return result, fmt.Errorf("decode event: %w", err)
			}
			result.events++
			// Up to three bytes short, where the cut fell inside a character.
			if t := e.Tool; t != nil && t.Category == event.Shell && len(t.Target) > privacy.MaxCommandBytes-4 {
				cut[e.Correlation.ToolUseID] = true
			}
			added, err := a.db.AddFindings(ctx, e, engine.Findings(e, security.Capture(e, fileReader(e.Provider.Name)), c))
			if err != nil {
				return result, err
			}
			result.added += added
		}
	}
}

func securityCmd() *cobra.Command {
	group := func(use, short string) *cobra.Command {
		return &cobra.Command{
			Use: use, Short: short, Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
		}
	}
	findings := group("findings", "Look at and triage findings")
	findings.AddCommand(findingsListCmd(),
		findingStatusCmd("ack", "Acknowledge a finding", store.FindingAcknowledged),
		findingStatusCmd("dismiss", "Dismiss a finding", store.FindingDismissed),
		findingStatusCmd("reopen", "Mark a finding open again", store.FindingOpen))
	cmd := group("security", "Security findings")
	cmd.AddCommand(scanCmd(), findings)
	return cmd
}

func scanCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "scan",
		Short: "Run the rules over what has been recorded",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := openApp(cmd.Context())
			if err != nil {
				return err
			}
			defer a.db.Close()
			engine, err := security.Load(a.home)
			if engine == nil {
				return err
			}
			if err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "warning: using the built-in rules only:", err)
			}
			key, err := security.Key(a.home)
			if err != nil {
				return err
			}
			userDir, err := os.UserHomeDir()
			if err != nil {
				return fmt.Errorf("find home dir: %w", err)
			}
			result, err := scan(cmd.Context(), a, engine, security.Context{Key: key, UserDir: userDir})
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "scanned %d events: %d new findings\n", result.events, result.added)
			fmt.Fprintln(out, "A scan sees only what was stored: redacted commands and paths, and which detectors matched.\n"+
				"File contents are checked as they happen, and cannot be rescanned.")
			if result.truncated > 0 {
				fmt.Fprintf(out, "%d commands were stored cut to %d bytes, so their ends were not checked.\n",
					result.truncated, privacy.MaxCommandBytes)
			}
			return nil
		},
	}
}

func findingsListCmd() *cobra.Command {
	var status, severity, session, since string
	var limit int
	var asJSONFlag bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List findings, most severe first",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if status == "all" {
				status = ""
			} else if !slices.Contains([]string{store.FindingOpen, store.FindingAcknowledged, store.FindingDismissed}, status) {
				return fmt.Errorf("--status must be open, acknowledged, dismissed or all")
			}
			if severity != "" && !slices.Contains(security.Severities, security.Severity(severity)) {
				return fmt.Errorf("--severity must be one of %v", security.Severities)
			}
			from, err := parseSince(since)
			if err != nil {
				return err
			}
			a, err := openApp(cmd.Context())
			if err != nil {
				return err
			}
			defer a.db.Close()
			filter := store.FindingFilter{Status: status, Severity: severity, Since: from, Limit: limit}
			if session != "" {
				found, err := a.db.GetSession(cmd.Context(), session, a.sessionFilter())
				if err != nil {
					return err
				}
				filter.SessionID = found.ID
			}
			findings, err := a.db.ListFindings(cmd.Context(), filter)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSONFlag {
				return writeJSON(out, findings)
			}
			if len(findings) == 0 {
				_, err = fmt.Fprintln(out, "no findings")
				return err
			}
			rows := [][]string{{"ID", "SEVERITY", "TIME", "SESSION", "RULE", "OUTCOME", "STATUS", "EVIDENCE"}}
			for _, f := range findings {
				rows = append(rows, []string{
					printable(f.ID, 0)[:min(shortFinding, len(f.ID))], f.Severity, timestamp(f.Time),
					shortID(f.SessionID), printable(f.Rule, 40), orDash(f.Outcome), f.Status, printable(f.Evidence, 80),
				})
			}
			return table(out, rows)
		},
	}
	cmd.Flags().StringVar(&status, "status", store.FindingOpen, "open, acknowledged, dismissed or all")
	cmd.Flags().StringVar(&severity, "severity", "", "only this severity")
	cmd.Flags().StringVar(&session, "session", "", "only this session (ID or prefix)")
	cmd.Flags().StringVar(&since, "since", "", "only findings within, e.g. 36h or 7d")
	cmd.Flags().IntVar(&limit, "limit", 50, "most findings to show, 0 for all")
	cmd.Flags().BoolVar(&asJSONFlag, "json", false, "print JSON")
	return cmd
}

func findingStatusCmd(use, short, status string) *cobra.Command {
	return &cobra.Command{
		Use:   use + " <id-or-prefix>...",
		Short: short,
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := openApp(cmd.Context())
			if err != nil {
				return err
			}
			defer a.db.Close()
			for _, prefix := range args {
				f, err := a.db.SetFindingStatus(cmd.Context(), strings.ToLower(prefix), status)
				if err != nil {
					return err
				}
				if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s %s %s\n", f.Status,
					f.ID[:min(shortFinding, len(f.ID))], printable(f.Rule, 0)); err != nil {
					return err
				}
			}
			return nil
		},
	}
}

// fileReader is how the agent that sent an event describes what it writes.
func fileReader(providerID string) security.FileReader {
	for _, p := range registry.All() {
		if p.ID() == providerID {
			return p.FileInput
		}
	}
	return nil
}
