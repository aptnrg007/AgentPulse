package server

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"time"

	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/proto"

	"github.com/aptnrg007/AgentPulse/internal/event"
	"github.com/aptnrg007/AgentPulse/internal/provider/claude"
	"github.com/aptnrg007/AgentPulse/internal/store"
	"github.com/aptnrg007/AgentPulse/internal/usage"
)

// maxExportBytes bounds one export, compressed or not.
const maxExportBytes = 16 << 20

const protobufType = "application/x-protobuf"

// Telemetry is the OTLP/HTTP receiver. It takes no token: Claude Code sends
// none. It only accepts what a web page cannot send without a CORS preflight.
func Telemetry(l net.Listener, db *store.Store, log *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/logs", func(w http.ResponseWriter, r *http.Request) {
		body, ok := readExport(w, r)
		if !ok {
			return
		}
		// LogsData is wire-compatible with the export request, whose package
		// would pull in gRPC.
		data := &logspb.LogsData{}
		if err := proto.Unmarshal(body, data); err != nil {
			log.Warn("telemetry could not be decoded", "error", err.Error())
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		requests, decisions := claude.ParseLogs(data, time.Now())
		if err := record(r.Context(), db, requests, decisions); err != nil {
			log.Error("telemetry not stored", "error", err.Error())
			http.Error(w, "try again", http.StatusServiceUnavailable) // the exporter retries
			return
		}
		// An empty body is a fully successful export response.
		w.Header().Set("Content-Type", protobufType)
	})
	// Metrics repeat what the log events say, so they are accepted and dropped.
	mux.HandleFunc("POST /v1/metrics", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := readExport(w, r); ok {
			w.Header().Set("Content-Type", protobufType)
		}
	})
	return localOnly(port(l), mux)
}

func record(ctx context.Context, db *store.Store, requests []usage.APIRequest, decisions []event.Envelope) error {
	var errs []error
	if err := db.IngestAPIRequests(ctx, requests); err != nil {
		errs = append(errs, err)
	}
	for _, e := range decisions {
		// One that can never be stored must not make the exporter retry forever.
		if err := db.Ingest(ctx, e); err != nil && !errors.Is(err, store.ErrInvalid) {
			errs = append(errs, fmt.Errorf("decision: %w", err))
		}
	}
	return errors.Join(errs...)
}

func readExport(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if r.Header.Get("Origin") != "" {
		http.Error(w, "not for browsers", http.StatusForbidden)
		return nil, false
	}
	if r.Header.Get("Content-Type") != protobufType {
		http.Error(w, "set OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf", http.StatusUnsupportedMediaType)
		return nil, false
	}
	var body io.Reader = http.MaxBytesReader(w, r.Body, maxExportBytes)
	if r.Header.Get("Content-Encoding") == "gzip" {
		zr, err := gzip.NewReader(body)
		if err != nil {
			http.Error(w, "bad gzip", http.StatusBadRequest)
			return nil, false
		}
		defer zr.Close()
		body = zr
	}
	data, err := io.ReadAll(io.LimitReader(body, maxExportBytes+1))
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return nil, false
	}
	if len(data) > maxExportBytes {
		http.Error(w, "too large", http.StatusRequestEntityTooLarge)
		return nil, false
	}
	return data, true
}
