package event

import (
	"strings"
	"time"
)

// Row is one line of a session's timeline.
type Row struct {
	Event Envelope `json:"event"`
	// Nested marks work done inside a subagent.
	Nested bool `json:"nested"`
	// Status is how it ended: ok, error: <class>, "no result", "rejected", or
	// a permission decision.
	Status     string `json:"status,omitempty"`
	DurationMS *int64 `json:"duration_ms,omitempty"`
	// Detail is the target, or what else best describes the event.
	Detail   string `json:"detail,omitempty"`
	Injected bool   `json:"injected,omitempty"`
}

// Timeline lays out one session's events, given oldest first. Subagents run
// alongside the main thread, so each one's events are gathered under its start.
func Timeline(events []Envelope) []Row {
	finished := map[NullString]bool{} // tool calls with a result
	rejected := map[NullString]bool{}
	agents := map[NullString][]Envelope{}
	started := map[NullString]time.Time{}
	for _, e := range events {
		switch e.Kind {
		case ToolCompleted, ToolFailed, PermissionDenied:
			finished[e.Correlation.ToolUseID] = true
		case AgentStarted:
			started[e.Correlation.AgentID] = e.Time
		case PermissionDecided:
			if e.data("decision") == "reject" {
				rejected[e.Correlation.ToolUseID] = true
			}
		}
		if id := e.Correlation.AgentID; id != "" && !hidden(e) {
			agents[id] = append(agents[id], e)
		}
	}

	row := func(e Envelope, nested bool) Row {
		r := Row{Event: e, Nested: nested}
		if t := e.Tool; t != nil {
			r.Detail = string(t.Target)
		}
		if o := e.Outcome; o != nil {
			r.Status = string(o.Status)
			if o.Error != "" {
				r.Status += ": " + string(o.Error)
			}
			// An Agent call returns as soon as the subagent is launched.
			if e.Tool == nil || e.Tool.Category != Agent {
				r.DurationMS = o.DurationMS
			}
		}
		switch e.Kind {
		case ToolStarted:
			switch {
			case finished[e.Correlation.ToolUseID]:
			case rejected[e.Correlation.ToolUseID]:
				r.Status = "rejected"
			default:
				r.Status = "no result"
			}
		case PermissionDecided:
			r.Status = strings.TrimSpace(e.data("decision") + " " + e.data("decision_source"))
		case PromptSubmitted:
			r.Injected, _ = e.ProviderData["injected"].(bool)
			r.Status = e.data("policy_action")
			if e.Content != nil {
				r.Detail = e.Content.Prompt
			}
		case AgentStarted, AgentStopped:
			r.Detail = string(e.Correlation.AgentType)
			if from, ok := started[e.Correlation.AgentID]; ok && e.Kind == AgentStopped {
				took := e.Time.Sub(from).Milliseconds()
				r.DurationMS = &took
			}
		case ContextCompacted:
			r.Detail = e.data("phase")
		case Notification:
			r.Detail = e.data("notification_type")
		case ProviderUnknown:
			r.Detail = e.data("hook_event_name")
		}
		return r
	}

	rows := []Row{}
	shown := map[NullString]bool{}
	for _, e := range events {
		if hidden(e) {
			continue
		}
		id := e.Correlation.AgentID
		if id == "" {
			rows = append(rows, row(e, false))
			continue
		}
		if shown[id] {
			continue
		}
		shown[id] = true
		for _, a := range agents[id] {
			rows = append(rows, row(a, a.Kind != AgentStarted))
		}
	}
	return rows
}

func (e Envelope) data(key string) string {
	v, _ := e.ProviderData[key].(string)
	return v
}

// hidden reports events that would only be noise: the automatic accept every
// tool call has, and a subagent stop that belongs to no started subagent, which
// Claude Code sends for its own background requests.
func hidden(e Envelope) bool {
	switch e.Kind {
	case PermissionDecided:
		return e.data("decision") == "accept" && e.data("decision_source") == "config"
	case AgentStopped:
		return e.Correlation.AgentType == ""
	case ModelRequested, ModelCompleted:
		return true // shown as usage
	}
	return false
}
