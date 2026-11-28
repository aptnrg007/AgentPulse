package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/aptnrg007/AgentPulse/internal/store"
)

// recordedFiles are what holds recorded data besides the database: events
// waiting to be stored, logs, and unredacted recordings made during
// development. Configuration, rules, prices and the key stay.
var recordedFiles = []string{"spool", "logs", "raw"}

func describe(d store.Deleted) string {
	return fmt.Sprintf("%d sessions, %d events, %d findings, %d usage records",
		d.Sessions, d.Events, d.Findings, d.APIRequests)
}

// reclaim removes deleted data from the database files.
func reclaim(ctx context.Context, db *store.Store) error {
	if err := db.Vacuum(ctx); err != nil {
		return fmt.Errorf("deleted, but the text may still be in the database files; "+
			"run `agentpulse data vacuum` later: %w", err)
	}
	return nil
}

func sessionsDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <id-or-prefix>",
		Short: "Delete one session and everything recorded about it",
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
			deleted, err := a.db.DeleteSession(cmd.Context(), session.ID)
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "deleted %s: %s\n",
				printable(session.ID, 0), describe(deleted)); err != nil {
				return err
			}
			return reclaim(cmd.Context(), a.db)
		},
	}
}

// confirmed asks the user to type yes.
func confirmed(in io.Reader, out io.Writer, question string) (bool, error) {
	if _, err := fmt.Fprintf(out, "%s\nType yes to continue: ", question); err != nil {
		return false, err
	}
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("read answer: %w", err)
	}
	return strings.TrimSpace(line) == "yes", nil
}

func dataCmd() *cobra.Command {
	var yes bool
	clear := &cobra.Command{
		Use:   "clear",
		Short: "Delete everything recorded",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := openApp(cmd.Context())
			if err != nil {
				return err
			}
			defer a.db.Close()
			out := cmd.OutOrStdout()
			if !yes {
				stats, err := a.db.Stats(cmd.Context())
				if err != nil {
					return err
				}
				ok, err := confirmed(cmd.InOrStdin(), out, fmt.Sprintf(
					"This deletes all recorded data in %s: %d sessions, %d events, the spool and the logs.\n"+
						"Settings, rules, prices and installed hooks are kept. It cannot be undone.",
					a.home, stats.Sessions, stats.Events))
				if err != nil {
					return err
				}
				if !ok {
					return errors.New("nothing was deleted")
				}
			}
			// Files first: a spooled event must not come back afterwards.
			for _, name := range recordedFiles {
				if err := os.RemoveAll(filepath.Join(a.home, name)); err != nil {
					return fmt.Errorf("remove %s: %w", name, err)
				}
			}
			deleted, err := a.db.Clear(cmd.Context())
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintln(out, "deleted", describe(deleted)); err != nil {
				return err
			}
			return reclaim(cmd.Context(), a.db)
		},
	}
	clear.Flags().BoolVar(&yes, "yes", false, "do not ask for confirmation")

	vacuum := &cobra.Command{
		Use:   "vacuum",
		Short: "Rebuild the database, returning space and erasing deleted data from it",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := openApp(cmd.Context())
			if err != nil {
				return err
			}
			defer a.db.Close()
			size := func() int64 {
				var total int64
				for _, suffix := range []string{"", "-wal"} {
					if info, err := os.Stat(filepath.Join(a.home, store.DBFile+suffix)); err == nil {
						total += info.Size()
					}
				}
				return total
			}
			before := size()
			if err := a.db.Vacuum(cmd.Context()); err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "%.1f KB -> %.1f KB\n", float64(before)/1024, float64(size())/1024)
			return err
		},
	}

	cmd := &cobra.Command{
		Use:   "data",
		Short: "Manage recorded data",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(clear, vacuum)
	return cmd
}
