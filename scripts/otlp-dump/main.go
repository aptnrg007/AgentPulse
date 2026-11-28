// Command otlp-dump is the throwaway M0.4 probe: an OTLP/HTTP protobuf endpoint
// on 127.0.0.1:4318 that shows what Claude Code's telemetry export sends.
//
// Attributes are printed as one JSON object per line. Each full request is also
// saved to $AGENTPULSE_HOME/raw/otel/ so that it can be anonymized into
// fixtures. Neither is redacted: they can hold your email and account IDs.
//
// Usage: go run ./scripts/otlp-dump
package main

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

const (
	addr     = "127.0.0.1:4318"
	maxBytes = 16 << 20
)

func main() {
	if err := serve(); err != nil {
		slog.Error("otlp-dump", "error", err)
		os.Exit(1)
	}
}

func serve() error {
	home := os.Getenv("AGENTPULSE_HOME")
	if home == "" {
		user, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("find home dir: %w", err)
		}
		home = filepath.Join(user, ".agentpulse")
	}
	dir := filepath.Join(home, "raw", "otel")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	slog.Info("listening", "addr", addr, "saving_to", dir)
	srv := &http.Server{Addr: addr, Handler: newHandler(dir, os.Stdout), ReadHeaderTimeout: 5 * time.Second}
	return srv.ListenAndServe()
}

type dumper struct {
	dir string
	mu  sync.Mutex // guards out and seq
	out io.Writer
	seq int
}

func newHandler(dir string, out io.Writer) http.Handler {
	d := &dumper{dir: dir, out: out}
	mux := http.NewServeMux()
	// LogsData and MetricsData are wire-compatible with the Export*ServiceRequest
	// messages, whose packages would pull in gRPC.
	mux.HandleFunc("POST /v1/logs", func(w http.ResponseWriter, r *http.Request) {
		msg := &logspb.LogsData{}
		d.receive(w, r, "logs", msg, func() []map[string]any { return logLines(msg) })
	})
	mux.HandleFunc("POST /v1/metrics", func(w http.ResponseWriter, r *http.Request) {
		msg := &metricspb.MetricsData{}
		d.receive(w, r, "metrics", msg, func() []map[string]any { return metricLines(msg) })
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		slog.Warn("unhandled request", "method", r.Method, "path", r.URL.Path)
		http.NotFound(w, r)
	})
	return mux
}

func (d *dumper) receive(w http.ResponseWriter, r *http.Request, signal string, msg proto.Message, lines func() []map[string]any) {
	fail := func(status int, err error) {
		slog.Error("rejected request", "signal", signal, "error", err,
			"content_type", r.Header.Get("Content-Type"))
		http.Error(w, http.StatusText(status), status)
	}
	if ct := r.Header.Get("Content-Type"); ct != "application/x-protobuf" {
		fail(http.StatusUnsupportedMediaType, errors.New("set OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf"))
		return
	}
	body, err := readBody(w, r)
	if err != nil {
		fail(http.StatusBadRequest, err)
		return
	}
	if err := proto.Unmarshal(body, msg); err != nil {
		fail(http.StatusBadRequest, fmt.Errorf("decode: %w", err))
		return
	}
	if err := d.write(signal, msg, lines()); err != nil {
		fail(http.StatusInternalServerError, err)
		return
	}
	// An empty body is a valid, fully successful export response.
	w.Header().Set("Content-Type", "application/x-protobuf")
}

func readBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	var body io.Reader = http.MaxBytesReader(w, r.Body, maxBytes)
	if r.Header.Get("Content-Encoding") == "gzip" {
		zr, err := gzip.NewReader(body)
		if err != nil {
			return nil, fmt.Errorf("gunzip: %w", err)
		}
		defer zr.Close()
		body = io.LimitReader(zr, maxBytes)
	}
	data, err := io.ReadAll(body)
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}
	return data, nil
}

func (d *dumper) write(signal string, msg proto.Message, lines []map[string]any) error {
	full, err := protojson.MarshalOptions{Multiline: true}.Marshal(msg)
	if err != nil {
		return fmt.Errorf("encode sample: %w", err)
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	d.seq++
	name := fmt.Sprintf("%d-%04d-%s.json", time.Now().UnixMilli(), d.seq, signal)
	if err := os.WriteFile(filepath.Join(d.dir, name), full, 0o600); err != nil {
		return fmt.Errorf("save sample: %w", err)
	}
	enc := json.NewEncoder(d.out)
	enc.SetEscapeHTML(false)
	for _, line := range lines {
		line["signal"], line["sample"] = signal, name
		if err := enc.Encode(line); err != nil {
			return fmt.Errorf("print: %w", err)
		}
	}
	return nil
}

func logLines(data *logspb.LogsData) []map[string]any {
	var lines []map[string]any
	for _, rl := range data.GetResourceLogs() {
		resource := attrs(rl.GetResource().GetAttributes())
		for _, sl := range rl.GetScopeLogs() {
			for _, rec := range sl.GetLogRecords() {
				lines = append(lines, map[string]any{
					"resource":   resource,
					"scope":      sl.GetScope().GetName(),
					"event_name": rec.GetEventName(),
					"body":       value(rec.GetBody()),
					"attributes": attrs(rec.GetAttributes()),
				})
			}
		}
	}
	return lines
}

func metricLines(data *metricspb.MetricsData) []map[string]any {
	var lines []map[string]any
	for _, rm := range data.GetResourceMetrics() {
		resource := attrs(rm.GetResource().GetAttributes())
		for _, sm := range rm.GetScopeMetrics() {
			for _, m := range sm.GetMetrics() {
				line := func(a []*commonpb.KeyValue, v any) {
					lines = append(lines, map[string]any{
						"resource": resource, "metric": m.GetName(), "unit": m.GetUnit(),
						"attributes": attrs(a), "value": v,
					})
				}
				// Only one of these getters returns points.
				for _, p := range append(m.GetSum().GetDataPoints(), m.GetGauge().GetDataPoints()...) {
					var v any = p.GetAsDouble()
					if i, ok := p.GetValue().(*metricspb.NumberDataPoint_AsInt); ok {
						v = i.AsInt
					}
					line(p.GetAttributes(), v)
				}
				for _, p := range m.GetHistogram().GetDataPoints() {
					line(p.GetAttributes(), map[string]any{"count": p.GetCount(), "sum": p.GetSum()})
				}
				if m.GetSum() == nil && m.GetGauge() == nil && m.GetHistogram() == nil {
					line(nil, "unprinted metric type; see the saved sample")
				}
			}
		}
	}
	return lines
}

func attrs(kvs []*commonpb.KeyValue) map[string]any {
	m := make(map[string]any, len(kvs))
	for _, kv := range kvs {
		m[kv.GetKey()] = value(kv.GetValue())
	}
	return m
}

func value(v *commonpb.AnyValue) any {
	switch x := v.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		return x.StringValue
	case *commonpb.AnyValue_BoolValue:
		return x.BoolValue
	case *commonpb.AnyValue_IntValue:
		return x.IntValue
	case *commonpb.AnyValue_DoubleValue:
		return x.DoubleValue
	case *commonpb.AnyValue_BytesValue:
		return x.BytesValue
	case *commonpb.AnyValue_KvlistValue:
		return attrs(x.KvlistValue.GetValues())
	case *commonpb.AnyValue_ArrayValue:
		out := []any{}
		for _, e := range x.ArrayValue.GetValues() {
			out = append(out, value(e))
		}
		return out
	default:
		return nil
	}
}
