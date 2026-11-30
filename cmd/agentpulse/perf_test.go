//go:build perf

package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/store"
)

// limit reads a time limit in milliseconds from the environment.
func limit(t *testing.T, name string, fallback int) time.Duration {
	t.Helper()
	v := os.Getenv(name)
	if v == "" {
		return time.Duration(fallback) * time.Millisecond
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return time.Duration(n) * time.Millisecond
}

// TestHookLatency runs the real binary once per event, as Claude Code does.
// The target is a p99 under 50 ms; AGENTPULSE_PERF_P99_MS loosens it on slow or
// shared machines.
func TestHookLatency(t *testing.T) {
	const runs = 500
	bin := filepath.Join(t.TempDir(), "agentpulse")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	home := t.TempDir()
	// As `install` leaves it: creating the database is not what is measured.
	db, err := store.Open(context.Background(), filepath.Join(home, store.DBFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	// A realistic response, with words the detectors have to look at.
	response := strings.Repeat("func main() { fmt.Println(token, password) }\\n", 400)

	var took []time.Duration
	for i := range runs {
		payload := `{"session_id":"s","hook_event_name":"PostToolUse","cwd":"/w","tool_name":"Bash",` +
			`"tool_use_id":"t` + strconv.Itoa(i) + `","tool_input":{"command":"git status && go test ./..."},` +
			`"tool_response":{"stdout":"` + response + `"}}`
		cmd := exec.Command(bin, "hook", "claude")
		cmd.Env = append(os.Environ(), "AGENTPULSE_HOME="+home)
		cmd.Stdin = bytes.NewReader([]byte(payload))
		start := time.Now()
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
		took = append(took, time.Since(start))
	}
	slices.Sort(took)
	p := func(q int) time.Duration { return took[(len(took)*q+99)/100-1] }
	t.Logf("p50 %v  p95 %v  p99 %v  max %v", p(50), p(95), p(99), took[len(took)-1])
	if max := limit(t, "AGENTPULSE_PERF_P99_MS", 50); p(99) > max {
		t.Errorf("p99 %v is over %v", p(99), max)
	}
	// A fast run that stored nothing would be meaningless. One in a hundred may
	// have been stalled by the machine and spooled instead.
	if log, err := os.ReadFile(filepath.Join(home, "logs", "hook.log")); err == nil {
		if found := problems(string(log), runs/100); len(found) > 0 {
			t.Errorf("the hook logged problems:\n%.500s", strings.Join(found, "\n"))
		}
	}
}
