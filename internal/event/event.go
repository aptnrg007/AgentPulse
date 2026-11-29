// Package event defines the envelope AgentPulse stores: one shape for every
// agent. See docs/event-schema.md and schema.json.
package event

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Spec identifies the envelope version that is written. SpecV0, what v0.1
// wrote, is still read: v1 only adds to it.
const (
	Spec   = "agentpulse.event/v1"
	SpecV0 = "agentpulse.event/v0"
)

// Kind says what happened.
type Kind string

// The kinds. Whether an agent reports model requests as events is one of its
// capabilities; Claude Code reports them only as telemetry (see package usage).
const (
	SessionStarted      Kind = "session.started"
	SessionEnded        Kind = "session.ended"
	PromptSubmitted     Kind = "prompt.submitted"
	ToolStarted         Kind = "tool.started"
	ToolCompleted       Kind = "tool.completed"
	ToolFailed          Kind = "tool.failed"
	PermissionRequested Kind = "permission.requested"
	PermissionDenied    Kind = "permission.denied"
	PermissionDecided   Kind = "permission.decided"
	AgentStarted        Kind = "agent.started"
	AgentStopped        Kind = "agent.stopped"
	TurnCompleted       Kind = "turn.completed"
	TurnFailed          Kind = "turn.failed"
	ContextCompacted    Kind = "context.compacted"
	Notification        Kind = "notification"
	ProviderUnknown     Kind = "provider.unknown"
	ModelRequested      Kind = "model.requested"
	ModelCompleted      Kind = "model.completed"
)

// Kinds lists every kind.
var Kinds = []Kind{
	SessionStarted, SessionEnded, PromptSubmitted, ToolStarted, ToolCompleted,
	ToolFailed, PermissionRequested, PermissionDenied, PermissionDecided, AgentStarted, AgentStopped,
	TurnCompleted, TurnFailed, ContextCompacted, Notification, ProviderUnknown,
	ModelRequested, ModelCompleted,
}

// aboutTool reports whether events of this kind must name a tool.
func (k Kind) aboutTool() bool {
	switch k {
	case ToolStarted, ToolCompleted, ToolFailed, PermissionRequested, PermissionDenied, PermissionDecided:
		return true
	}
	return false
}

// Category groups tools across providers.
type Category string

// The tool categories.
const (
	Shell     Category = "shell"
	FileRead  Category = "file.read"
	FileWrite Category = "file.write"
	Search    Category = "search"
	Web       Category = "web"
	Agent     Category = "agent"
	MCP       Category = "mcp"
	Task      Category = "task"
	Other     Category = "other"
)

// Categories lists every category.
var Categories = []Category{Shell, FileRead, FileWrite, Search, Web, Agent, MCP, Task, Other}

// Status is how a tool call or turn ended.
type Status string

// The statuses.
const (
	OK     Status = "ok"
	Failed Status = "error"
)

// NullString is a string whose empty value is written as JSON null.
type NullString string

// MarshalJSON implements json.Marshaler.
func (s NullString) MarshalJSON() ([]byte, error) {
	if s == "" {
		return []byte("null"), nil
	}
	return json.Marshal(string(s))
}

// Envelope is one event. Until privacy redaction has run, Tool.Target and
// Content hold raw input and must not be written anywhere.
type Envelope struct {
	Spec      string    `json:"spec"`
	ID        string    `json:"id"`
	Time      time.Time `json:"time"`
	Provider  Provider  `json:"provider"`
	SessionID string    `json:"session_id"`
	// Project is null until the writer resolves it from the working directory.
	Project *Project `json:"project"`
	Kind    Kind     `json:"kind"`
	// EventName is what the agent calls the event.
	EventName string `json:"event_name,omitempty"`
	// Model and Usage are absent unless the agent reports them.
	Model       *Model      `json:"model,omitempty"`
	Usage       *Usage      `json:"usage,omitempty"`
	Correlation Correlation `json:"correlation"`
	Tool        *Tool       `json:"tool"`
	Outcome     *Outcome    `json:"outcome"`
	Privacy     Privacy     `json:"privacy"`
	// Content is only persisted when content capture is enabled.
	Content      *Content       `json:"content,omitempty"`
	ProviderData map[string]any `json:"provider_data"`
	// Findings are the security rules this event matched.
	Findings []Finding `json:"findings,omitempty"`

	// Output is raw tool output, carried only so that it can be scanned. It is
	// never encoded.
	Output []byte `json:"-"`
}

// Finding is one security rule matched by an event.
type Finding struct {
	// Fingerprint identifies the finding: the same one found again is the same.
	Fingerprint string `json:"fingerprint"`
	Rule        string `json:"rule"`
	Category    string `json:"category"`
	Severity    string `json:"severity"`
	// Source is where it was seen: command, content, path or secret.
	Source string `json:"source"`
	// Evidence is redacted.
	Evidence string `json:"evidence"`
}

// Provider is the assistant that produced the event.
type Provider struct {
	Name    string     `json:"name"`
	Version NullString `json:"version"`
}

// Model is the model an event is about.
type Model struct {
	// Vendor is who makes the model, which need not be who makes the agent.
	// It is absent when the name is not recognised.
	Vendor string `json:"vendor,omitempty"`
	Name   string `json:"name"`
}

// Usage is what one model request consumed. A count the agent does not report
// is absent, never zero.
type Usage struct {
	// Input is input that was not read from or written to a cache.
	Input      *int64 `json:"input,omitempty"`
	Output     *int64 `json:"output,omitempty"`
	CacheRead  *int64 `json:"cache_read,omitempty"`
	CacheWrite *int64 `json:"cache_write,omitempty"`
	// Reasoning and Total are as reported: Reasoning may be part of Output.
	Reasoning *int64 `json:"reasoning,omitempty"`
	Total     *int64 `json:"total,omitempty"`
}

// Project is the repository or directory a session works in.
type Project struct {
	ID   string `json:"id"`
	Root string `json:"root"`
}

// Correlation links related events.
type Correlation struct {
	PromptID  NullString `json:"prompt_id"`
	ToolUseID NullString `json:"tool_use_id"`
	AgentID   NullString `json:"agent_id"`
	AgentType NullString `json:"agent_type"`
	// RequestID pairs the start and end of a model request.
	RequestID NullString `json:"request_id,omitempty"`
}

// Tool describes the tool an event is about.
type Tool struct {
	Name     string   `json:"name"`
	Category Category `json:"category"`
	// Target is what the tool acted on: a path, command, pattern or host.
	Target    NullString `json:"target"`
	MCPServer NullString `json:"mcp_server"`
}

// Outcome says how something ended.
type Outcome struct {
	Status     Status `json:"status"`
	DurationMS *int64 `json:"duration_ms"`
	// Error is a short class such as "exit code 1", never tool output.
	Error NullString `json:"error"`
}

// Privacy records what redaction did. It never holds content.
type Privacy struct {
	ContentCaptured bool          `json:"content_captured"`
	Redactions      int           `json:"redactions"`
	DetectorHits    []DetectorHit `json:"detector_hits"`
}

// DetectorHit counts the matches of one detector rule.
type DetectorHit struct {
	Rule  string `json:"rule"`
	Count int    `json:"count"`
}

// Content is what the user or the model wrote.
type Content struct {
	Prompt    string          `json:"prompt,omitempty"`
	ToolInput json.RawMessage `json:"tool_input,omitempty"`
}

// Validate checks the invariants that schema.json also describes.
func (e Envelope) Validate() error {
	var errs []error
	check := func(ok bool, format string, args ...any) {
		if !ok {
			errs = append(errs, fmt.Errorf(format, args...))
		}
	}

	check(e.Spec == Spec || e.Spec == SpecV0, "spec is %q", e.Spec)
	check(idPattern.MatchString(e.ID), "malformed id %q", e.ID)
	check(!e.Time.IsZero(), "time is missing")
	_, offset := e.Time.Zone()
	check(offset == 0, "time is not UTC")
	check(e.Provider.Name != "", "provider.name is missing")
	id, ok := strings.CutPrefix(e.SessionID, e.Provider.Name+":")
	check(ok && id != "", "session_id %q is not <provider>:<id>", e.SessionID)
	check(slices.Contains(Kinds, e.Kind), "unknown kind %q", e.Kind)
	check(!e.Kind.aboutTool() || e.Tool != nil, "%s needs a tool", e.Kind)

	if p := e.Project; p != nil {
		check(p.ID == ProjectID(p.Root), "project.id does not match project.root")
		check(filepath.IsAbs(p.Root), "project.root is not absolute")
	}
	if t := e.Tool; t != nil {
		check(t.Name != "", "tool.name is missing")
		check(slices.Contains(Categories, t.Category), "unknown category %q", t.Category)
	}
	if o := e.Outcome; o != nil {
		check(o.Status == OK || o.Status == Failed, "unknown status %q", o.Status)
		check(o.DurationMS == nil || *o.DurationMS >= 0, "negative duration")
	}
	if m := e.Model; m != nil {
		check(m.Name != "", "model.name is missing")
	}
	if u := e.Usage; u != nil {
		for _, n := range []*int64{u.Input, u.Output, u.CacheRead, u.CacheWrite, u.Reasoning, u.Total} {
			check(n == nil || *n >= 0, "negative token count")
		}
	}
	check(e.Privacy.Redactions >= 0, "negative redaction count")
	for _, h := range e.Privacy.DetectorHits {
		check(h.Rule != "" && h.Count > 0, "empty detector hit")
	}
	for _, f := range e.Findings {
		check(f.Fingerprint != "" && f.Rule != "" && f.Category != "" && f.Severity != "" && f.Source != "",
			"incomplete finding %q", f.Rule)
	}
	check(e.Content == nil || e.Privacy.ContentCaptured, "content present but not marked captured")
	return errors.Join(errs...)
}
