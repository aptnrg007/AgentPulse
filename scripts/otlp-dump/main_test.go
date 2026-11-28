package main

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"
)

func TestHandler(t *testing.T) {
	attr := []*commonpb.KeyValue{{
		Key:   "session.id",
		Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "abc"}},
	}}
	logs := &logspb.LogsData{ResourceLogs: []*logspb.ResourceLogs{{
		ScopeLogs: []*logspb.ScopeLogs{{LogRecords: []*logspb.LogRecord{{Attributes: attr}}}},
	}}}
	metrics := &metricspb.MetricsData{ResourceMetrics: []*metricspb.ResourceMetrics{{
		ScopeMetrics: []*metricspb.ScopeMetrics{{Metrics: []*metricspb.Metric{{
			Name: "tokens",
			Data: &metricspb.Metric_Sum{Sum: &metricspb.Sum{DataPoints: []*metricspb.NumberDataPoint{{
				Attributes: attr,
				Value:      &metricspb.NumberDataPoint_AsInt{AsInt: 42},
			}}}},
		}}}},
	}}}

	tests := []struct {
		name, path, contentType string
		msg                     proto.Message
		gzip                    bool
		status                  int
		printed                 []string
	}{
		{"logs", "/v1/logs", "application/x-protobuf", logs, false, 200, []string{`"session.id":"abc"`}},
		{"gzipped metrics", "/v1/metrics", "application/x-protobuf", metrics, true, 200,
			[]string{`"metric":"tokens"`, `"value":42`, `"session.id":"abc"`}},
		{"json protocol", "/v1/logs", "application/json", logs, false, 415, nil},
		{"traces", "/v1/traces", "application/x-protobuf", logs, false, 404, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body, err := proto.Marshal(tt.msg)
			if err != nil {
				t.Fatal(err)
			}
			if tt.gzip {
				var buf bytes.Buffer
				zw := gzip.NewWriter(&buf)
				zw.Write(body)
				zw.Close()
				body = buf.Bytes()
			}
			req := httptest.NewRequest(http.MethodPost, tt.path, bytes.NewReader(body))
			req.Header.Set("Content-Type", tt.contentType)
			if tt.gzip {
				req.Header.Set("Content-Encoding", "gzip")
			}
			dir, out, rec := t.TempDir(), &strings.Builder{}, httptest.NewRecorder()
			newHandler(dir, out).ServeHTTP(rec, req)

			if rec.Code != tt.status {
				t.Fatalf("status = %d, want %d", rec.Code, tt.status)
			}
			for _, want := range tt.printed {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output %q lacks %q", out.String(), want)
				}
			}
			saved, err := filepath.Glob(filepath.Join(dir, "*.json"))
			if err != nil {
				t.Fatal(err)
			}
			if want := min(len(tt.printed), 1); len(saved) != want {
				t.Fatalf("saved %d samples, want %d", len(saved), want)
			}
			if len(saved) == 1 {
				info, err := os.Stat(saved[0])
				if err != nil || info.Mode().Perm() != 0o600 {
					t.Errorf("sample mode = %v, err = %v", info.Mode(), err)
				}
			}
		})
	}
}
