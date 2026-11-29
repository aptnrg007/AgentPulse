package event

import (
	"encoding/json"
	"os"
	"testing"
)

func TestVendor(t *testing.T) {
	for model, want := range map[string]string{
		"claude-opus-5-5": "anthropic", "us.anthropic.claude-sonnet-5-5": "anthropic",
		"gpt-6-luna": "openai", "o3": "openai", "o4-mini": "openai", "codex-mini": "openai",
		"gemini-3.6-flash-medium": "google", "grok-4": "xai",
		"": "", "opus": "", "ollama/llama": "", "o": "", "o3x": "",
	} {
		if got := Vendor(model); got != want {
			t.Errorf("Vendor(%q) = %q, want %q", model, got, want)
		}
	}
}

// An event v0.1 stored or spooled is still valid and reads the same.
func TestReadsV0(t *testing.T) {
	data, err := os.ReadFile("testdata/v0_tool_completed.json")
	if err != nil {
		t.Fatal(err)
	}
	var e Envelope
	if err := json.Unmarshal(data, &e); err != nil {
		t.Fatal(err)
	}
	if e.Spec != SpecV0 || e.Model != nil || e.Usage != nil {
		t.Fatalf("read as %+v", e)
	}
	if err := e.Validate(); err != nil {
		t.Fatal(err)
	}
	e.ProviderData["model"] = "claude-opus-5-5"
	if got := e.ModelName(); got != "claude-opus-5-5" {
		t.Errorf("ModelName = %q", got)
	}
}
