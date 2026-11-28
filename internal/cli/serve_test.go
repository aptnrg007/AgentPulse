package cli

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/privacy"
	"github.com/aptnrg007/AgentPulse/internal/provider/claude"
	"github.com/aptnrg007/AgentPulse/internal/store"
)

func TestServe(t *testing.T) {
	sandbox(t)
	home := os.Getenv("AGENTPULSE_HOME")
	e, err := claude.Normalize([]byte(`{"session_id":"s","hook_event_name":"Stop"}`), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	privacy.Apply(&e, privacy.Policy{})
	if err := store.AppendSpool(home, e); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r, w := io.Pipe()
	cmd := New()
	cmd.SetOut(w)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"serve", "--port", "0", "--otlp-port", "0"})
	done := make(chan error, 1)
	go func() {
		done <- cmd.ExecuteContext(ctx)
		w.Close()
	}()

	lines := bufio.NewScanner(r)
	var url, output string
	for url == "" && lines.Scan() {
		output += lines.Text() + "\n"
		url = regexp.MustCompile(`http://127\.0\.0\.1:\d+/\?token=\w+`).FindString(lines.Text())
	}
	if url == "" || !strings.Contains(output, "replayed 1 spooled events") {
		t.Fatalf("output %q", output)
	}
	go func() { _, _ = io.Copy(io.Discard, r) }()

	res, err := http.Get(url) // redirects, but without a cookie jar
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d", res.StatusCode)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not stop")
	}
	log, err := os.ReadFile(home + "/logs/serve.log")
	if err != nil || strings.Contains(string(log), strings.SplitAfter(url, "token=")[1]) {
		t.Errorf("log %q, %v", log, err)
	}
}
