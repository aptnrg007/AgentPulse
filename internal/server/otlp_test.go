package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/aptnrg007/AgentPulse/internal/event"
	"github.com/aptnrg007/AgentPulse/internal/store"
)

func export(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile("../provider/claude/testdata/otel/" + name)
	if err != nil {
		t.Fatal(err)
	}
	data := &logspb.LogsData{}
	if err := protojson.Unmarshal(raw, data); err != nil {
		t.Fatal(err)
	}
	encoded, err := proto.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

func TestTelemetry(t *testing.T) {
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), store.DBFile))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	base, _ := start(t, func(l net.Listener) http.Handler {
		return Telemetry(l, db, slog.New(slog.DiscardHandler))
	})

	post := func(path string, body []byte, change func(*http.Request)) int {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, base+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", protobufType)
		if change != nil {
			change(req)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		_, _ = io.Copy(io.Discard, res.Body)
		return res.StatusCode
	}
	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	zw.Write(export(t, "02-logs.json"))
	zw.Close()
	logs := export(t, "01-logs.json")
	header := func(k, v string) func(*http.Request) { return func(r *http.Request) { r.Header.Set(k, v) } }

	for name, got := range map[string][2]int{
		"logs":    {post("/v1/logs", logs, nil), 200},
		"again":   {post("/v1/logs", logs, nil), 200},
		"gzipped": {post("/v1/logs", zipped.Bytes(), header("Content-Encoding", "gzip")), 200},
		"metrics": {post("/v1/metrics", []byte{}, nil), 200},
		"traces":  {post("/v1/traces", logs, nil), 404},
		"json":    {post("/v1/logs", []byte("{}"), header("Content-Type", "application/json")), 415},
		"browser": {post("/v1/logs", logs, header("Origin", "http://evil.example")), 403},
		"host":    {post("/v1/logs", logs, func(r *http.Request) { r.Host = "evil.example" }), 403},
		"garbage": {post("/v1/logs", []byte("\xff\xff\xff"), nil), 400},
	} {
		if got[0] != got[1] {
			t.Errorf("%s: status %d, want %d", name, got[0], got[1])
		}
	}

	stats, err := db.Stats(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	decisions, err := db.ListEvents(context.Background(), store.EventFilter{Kind: event.PermissionDecided})
	if err != nil {
		t.Fatal(err)
	}
	if len(decisions) != 1 || stats.APIRequests != 2 {
		t.Errorf("%d decisions, %d requests; want 1 and 2", len(decisions), stats.APIRequests)
	}

	// A database that cannot be written asks the exporter to retry.
	db.Close()
	if got := post("/v1/logs", logs, nil); got != http.StatusServiceUnavailable {
		t.Errorf("closed database: %d", got)
	}
}
