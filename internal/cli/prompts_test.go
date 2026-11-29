package cli

import (
	"strings"
	"testing"

	"github.com/aptnrg007/AgentPulse/internal/event"
)

func TestConfigSetPrompts(t *testing.T) {
	sandbox(t)
	if out := execute(t, "config", "set", "capture.prompts", "false"); !strings.Contains(out, "Prompts: not stored") ||
		!strings.Contains(out, "already stored are kept") {
		t.Errorf("off: %s", out)
	}
	if out := execute(t, "config", "show"); !strings.Contains(out, "prompts = false") {
		t.Errorf("show: %s", out)
	}
	if out := execute(t, "config", "set", "capture.prompts", "true"); !strings.Contains(out, "Prompts: stored") {
		t.Errorf("on: %s", out)
	}
	for _, args := range [][]string{
		{"config", "set", "capture.tool_inputs", "true"},
		{"config", "set", "capture.prompts", "maybe"},
		{"config", "set", "capture.prompts"},
	} {
		cmd := New()
		cmd.SetOut(&strings.Builder{})
		cmd.SetErr(&strings.Builder{})
		cmd.SetArgs(args)
		if err := cmd.ExecuteContext(t.Context()); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
}

// A stored prompt shows in the timeline, as one line.
func TestTimelineShowsThePrompt(t *testing.T) {
	e := event.Envelope{Kind: event.PromptSubmitted,
		Content: &event.Content{Prompt: "fix the\nbug \x1b[31m" + strings.Repeat("x", 200)}}
	row := timeline([]event.Envelope{e})[0]
	if !strings.HasPrefix(row[3], "fix the") || strings.ContainsAny(row[3], "\n\x1b") || len([]rune(row[3])) > 81 {
		t.Errorf("detail = %q", row[3])
	}
}
