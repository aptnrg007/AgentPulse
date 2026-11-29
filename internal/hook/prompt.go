package hook

import (
	"slices"
	"strings"

	"github.com/aptnrg007/AgentPulse/internal/event"
	"github.com/aptnrg007/AgentPulse/internal/policy"
	"github.com/aptnrg007/AgentPulse/internal/privacy"
	"github.com/aptnrg007/AgentPulse/internal/provider"
	"github.com/aptnrg007/AgentPulse/internal/security"
)

// enforce applies the prompt policy to an event that has not been redacted yet,
// and returns what to print to the agent, if anything. head is the start of a
// payload too large to keep. Every failure lets the prompt through.
func (h *handler) enforce(e *event.Envelope, head []byte) []byte {
	enforcer, able := h.provider.(provider.PromptEnforcer)
	// A prompt the agent wrote itself is not the user's to rewrite.
	if injected, _ := e.ProviderData["injected"].(bool); !able || injected || e.Kind != event.PromptSubmitted {
		return nil
	}
	p, err := policy.Load(h.home)
	if err != nil {
		h.log.Warn("prompt policy ignored", "error", err.Error())
	}
	if p.Prompts == policy.Skip {
		return nil
	}

	var text string
	if e.Content != nil {
		text = e.Content.Prompt
	}
	if head != nil {
		text = string(head)
	}
	var kinds []string
	for _, hit := range privacy.Scan(text) {
		// The detector's name only: never anything from the prompt.
		kind := strings.ReplaceAll(strings.TrimPrefix(hit.Rule, "secret."), "_", " ")
		if !slices.Contains(kinds, kind) {
			kinds = append(kinds, kind)
		}
	}
	if len(kinds) == 0 {
		return nil
	}

	found := "it appears to contain a secret (" + strings.Join(kinds, ", ") + ")"
	if p.Prompts == policy.Block {
		e.ProviderData["policy_action"] = "blocked"
		return enforcer.PromptReply(true, "AgentPulse blocked this prompt: "+found+
			". Remove it and send again. To only be warned instead: agentpulse policy set prompts warn")
	}
	e.ProviderData["policy_action"] = "warned"
	return enforcer.PromptReply(false, "AgentPulse warning about your prompt: "+found+".")
}

// notice returns what to print to tell the user of the event's serious
// findings, if they asked to be told. It names the rules that matched, never
// anything from the event.
func (h *handler) notice(e event.Envelope) []byte {
	notifier, able := h.provider.(provider.Notifier)
	if injected, _ := e.ProviderData["injected"].(bool); !able || injected {
		return nil
	}
	var matched []string
	for _, f := range e.Findings {
		text := f.Rule + " (" + f.Severity + ")"
		if slices.Contains(noticeSeverities, f.Severity) && !slices.Contains(matched, text) {
			matched = append(matched, text)
		}
	}
	if len(matched) == 0 {
		return nil
	}
	p, err := policy.Load(h.home)
	if err != nil {
		h.log.Warn("prompt policy ignored", "error", err.Error())
	}
	if !p.Notices {
		return nil
	}
	return notifier.Notice(e.EventName, "AgentPulse noticed: "+strings.Join(matched, ", ")+
		". Nothing was stopped. See: agentpulse security findings list")
}

var noticeSeverities = []string{string(security.High), string(security.Critical)}
