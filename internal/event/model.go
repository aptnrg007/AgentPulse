package event

import (
	"regexp"
	"strings"
)

// openAIReasoning are OpenAI's names such as "o3" and "o4-mini".
var openAIReasoning = regexp.MustCompile(`^o\d+($|-)`)

// Vendor is who makes the model of that name, or "" if it is not recognised.
func Vendor(model string) string {
	name := strings.ToLower(model)
	switch {
	// Also behind a gateway's prefix, as in "us.anthropic.claude-…".
	case strings.Contains(name, "claude"):
		return "anthropic"
	case strings.HasPrefix(name, "gpt-"), strings.HasPrefix(name, "codex-"), openAIReasoning.MatchString(name):
		return "openai"
	case strings.HasPrefix(name, "gemini-"):
		return "google"
	case strings.HasPrefix(name, "grok-"):
		return "xai"
	}
	return ""
}

// NewModel describes the model of that name, or is nil if there is none.
func NewModel(name string) *Model {
	if name == "" {
		return nil
	}
	return &Model{Vendor: Vendor(name), Name: name}
}

// ModelName is the model an event reports. Events written by v0.1 have it only
// in ProviderData.
func (e Envelope) ModelName() string {
	if e.Model != nil {
		return e.Model.Name
	}
	name, _ := e.ProviderData["model"].(string)
	return name
}
