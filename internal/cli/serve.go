package cli

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/aptnrg007/AgentPulse/internal/server"
	"github.com/aptnrg007/AgentPulse/internal/store"
)

func serveCmd() *cobra.Command {
	var port, otlpPort int
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Serve the dashboard on 127.0.0.1",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			a, err := openApp(ctx)
			if err != nil {
				return err
			}
			defer a.db.Close()
			var upkeep sync.WaitGroup
			defer func() { stop(); upkeep.Wait() }()
			log, closeLog, err := serveLogger(a.home, a.cfg.Log.Level)
			if err != nil {
				return err
			}
			defer closeLog()

			out := cmd.OutOrStdout()
			// Not fatal: serving what is stored still works.
			switch replayed, err := a.db.ReplaySpool(ctx, a.home, 0); {
			case err != nil:
				log.Warn("spool replay failed", "error", err.Error())
				fmt.Fprintln(cmd.ErrOrStderr(), "warning: spool replay failed:", err)
			case replayed.Ingested+replayed.Rejected > 0:
				fmt.Fprintf(out, "replayed %d spooled events, rejected %d\n", replayed.Ingested, replayed.Rejected)
			}

			if days := a.cfg.Retention.Days; days > 0 {
				upkeep.Go(func() { prune(ctx, a.db, days, log) })
			}

			listener, err := server.Listen(port)
			if err != nil {
				return err
			}
			token, err := server.NewToken()
			if err != nil {
				return err
			}
			api := &server.API{DB: a.db, Home: a.home, Log: log,
				IdleTimeout: time.Duration(a.cfg.Sessions.IdleTimeout)}
			endpoints := []server.Endpoint{{Listener: listener, Handler: server.App(listener, token, api)}}
			// Not fatal either: another collector may hold the port.
			if telemetry, err := server.Listen(otlpPort); err != nil {
				log.Warn("no telemetry receiver", "error", err.Error())
				fmt.Fprintln(cmd.ErrOrStderr(), "warning: usage will not be recorded:", err)
			} else {
				endpoints = append(endpoints, server.Endpoint{Listener: telemetry,
					Handler: server.Telemetry(telemetry, a.db, log)})
				fmt.Fprintf(out, "Receiving telemetry on http://%s\n", telemetry.Addr())
			}
			if _, err := fmt.Fprintf(out, "AgentPulse is at %s\nPress Ctrl-C to stop.\n",
				server.URL(listener, token)); err != nil {
				return err
			}
			return server.Run(ctx, log, endpoints...)
		},
	}
	cmd.Flags().IntVar(&port, "port", 7777, "dashboard port, 0 for any free one")
	cmd.Flags().IntVar(&otlpPort, "otlp-port", 4318, "telemetry (OTLP/HTTP) port, 0 for any free one")
	return cmd
}

// serveLogger logs JSON to <home>/logs/serve.log.
func serveLogger(home, level string) (*slog.Logger, func(), error) {
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(level)); err != nil {
		return nil, nil, fmt.Errorf("log level: %w", err)
	}
	dir := filepath.Join(home, "logs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, fmt.Errorf("create log dir: %w", err)
	}
	f, err := os.OpenFile(filepath.Join(dir, "serve.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, nil, fmt.Errorf("open log: %w", err)
	}
	return slog.New(slog.NewJSONHandler(f, &slog.HandlerOptions{Level: lvl})), func() { _ = f.Close() }, nil
}

// pruneCheck is how often serve looks whether the daily pruning is due.
const pruneCheck = time.Hour

// prune applies the retention setting until ctx ends.
func prune(ctx context.Context, db *store.Store, days int, log *slog.Logger) {
	ticker := time.NewTicker(pruneCheck)
	defer ticker.Stop()
	for {
		now := time.Now()
		switch deleted, err := db.PruneIfDue(ctx, now, now.AddDate(0, 0, -days)); {
		case err != nil && ctx.Err() == nil:
			log.Warn("pruning failed", "error", err.Error())
		case deleted.Sessions > 0:
			log.Info("pruned old sessions", "sessions", deleted.Sessions, "events", deleted.Events)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
