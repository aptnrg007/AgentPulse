// Package codex adapts OpenAI Codex's hook payloads to event envelopes. What
// was recorded from a real session is in docs/providers/codex.md; the rest
// follows OpenAI's published schemas and is unverified.
package codex

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/event"
)

// Provider is the provider name in envelopes.
const Provider = "codex"

// TestedVersion is the newest Codex version with recorded fixtures.
const TestedVersion = "0.172.0"

// payload holds the fields AgentPulse reads. Others are ignored.
type payload struct {
	HookEventName  string `json:"hook_event_name"`
	SessionID      string `json:"session_id"`
	TurnID         string `json:"turn_id"`
	TranscriptPath string `json:"transcript_path"`
	Cwd            string `json:"cwd"`
	PermissionMode string `json:"permission_mode"`
	Model          string `json:"model"`
	AgentID        string `json:"agent_id"`
	AgentType      string `json:"agent_type"`

	ToolName     string          `json:"tool_name"`
	ToolUseID    string          `json:"tool_use_id"`
	ToolInput    json.RawMessage `json:"tool_input"`
	ToolResponse json.RawMessage `json:"tool_response"`

	Prompt  string `json:"prompt"`
	Source  string `json:"source"`
	Reason  string `json:"reason"`
	Trigger string `json:"trigger"`

	RequestID     string      `json:"request_id"`
	AttemptNumber int         `json:"attempt_number"`
	Kind          string      `json:"kind"`
	Status        string      `json:"status"`
	TokenUsage    *tokenUsage `json:"token_usage"`
}

// tokenUsage is as Codex reports it: the cached input is part of the input.
type tokenUsage struct {
	Input      *int64 `json:"input_tokens"`
	Cached     *int64 `json:"cached_input_tokens"`
	CacheWrite *int64 `json:"cache_write_input_tokens"`
	Output     *int64 `json:"output_tokens"`
	Reasoning  *int64 `json:"reasoning_output_tokens"`
	Total      *int64 `json:"total_tokens"`
}

var kinds = map[string]event.Kind{
	"SessionStart":      event.SessionStarted,
	"SessionEnd":        event.SessionEnded,
	"UserPromptSubmit":  event.PromptSubmitted,
	"PreToolUse":        event.ToolStarted,
	"PostToolUse":       event.ToolCompleted,
	"PermissionRequest": event.PermissionRequested,
	"Stop":              event.TurnCompleted,
	"Interrupt":         event.TurnFailed,
	"SubagentStart":     event.AgentStarted,
	"SubagentStop":      event.AgentStopped,
	"PreCompact":        event.ContextCompacted,
	"PostCompact":       event.ContextCompacted,
	"PreModelRequest":   event.ModelRequested,
	"PostModelRequest":  event.ModelCompleted,
}

var categories = map[string]event.Category{
	"Bash": event.Shell, "apply_patch": event.FileWrite,
	"update_plan": event.Task, "spawn_agent": event.Agent, "Agent": event.Agent,
	"webrun": event.Web, // web search
}

// collaboration starts the names of the tools that run subagents, such as
// "collaborationspawn_agent".
const collaboration = "collaboration"

// Normalize turns one hook payload into an envelope. It is pure.
//
// The envelope holds raw input in Tool.Target, Content and Output. It must go
// through privacy redaction before anything is written.
func Normalize(raw []byte, receivedAt time.Time) (event.Envelope, error) {
	var p payload
	if err := json.Unmarshal(raw, &p); err != nil {
		// A field of an unexpected type is skipped; the rest still decodes.
		var mismatch *json.UnmarshalTypeError
		if !errors.As(err, &mismatch) {
			return event.Envelope{}, fmt.Errorf("decode hook payload: %w", err)
		}
	}
	if p.SessionID == "" {
		return event.Envelope{}, errors.New("hook payload has no session_id")
	}
	kind, known := kinds[p.HookEventName]
	if !known {
		kind = event.ProviderUnknown
	}
	at := receivedAt.UTC().Truncate(time.Millisecond)
	e := event.Envelope{
		Spec:      event.Spec,
		Time:      at,
		Provider:  event.Provider{Name: Provider},
		SessionID: Provider + ":" + p.SessionID,
		Kind:      kind,
		EventName: p.HookEventName,
		Model:     event.NewModel(p.Model),
		Correlation: event.Correlation{
			// A turn is what other agents call a prompt.
			PromptID:  event.NullString(p.TurnID),
			ToolUseID: event.NullString(p.ToolUseID),
			AgentID:   event.NullString(p.AgentID),
			AgentType: event.NullString(p.AgentType),
			RequestID: event.NullString(p.RequestID),
		},
		Privacy:      event.Privacy{DetectorHits: []event.DetectorHit{}},
		ProviderData: providerData(p, kind),
	}

	// The natural key, if any, that makes a replayed event land on itself.
	key := ""
	switch kind {
	case event.ToolStarted, event.ToolCompleted, event.PermissionRequested:
		if kind != event.PermissionRequested {
			key = p.ToolUseID
		}
		e.Tool = tool(p)
		if len(p.ToolInput) > 0 && string(p.ToolInput) != "null" {
			e.Content = &event.Content{ToolInput: p.ToolInput}
		}
	case event.PromptSubmitted:
		// Not keyed by the turn: a turn may be given a second prompt.
		if p.Prompt != "" {
			e.Content = &event.Content{Prompt: p.Prompt}
		}
	case event.ModelRequested, event.ModelCompleted:
		if p.RequestID != "" {
			key = p.RequestID + "/" + strconv.Itoa(p.AttemptNumber)
		}
	}

	switch kind {
	case event.ToolCompleted:
		// No outcome: Codex does not say whether the tool succeeded.
		e.Output = p.ToolResponse
	case event.TurnCompleted:
		e.Outcome = &event.Outcome{Status: event.OK}
	case event.TurnFailed:
		e.Outcome = &event.Outcome{Status: event.Failed, Error: "interrupted"}
	case event.ModelCompleted:
		switch p.Status {
		case "completed":
			e.Outcome = &event.Outcome{Status: event.OK}
		case "failed", "cancelled":
			e.Outcome = &event.Outcome{Status: event.Failed, Error: event.NullString(p.Status)}
		}
		e.Usage = usageOf(p.TokenUsage)
	}

	if key != "" {
		e.ID = event.DerivedID(Provider, p.SessionID, kind, key)
	} else {
		e.ID = event.TimeID(at, raw)
	}
	return e, nil
}

// usageOf takes the cached input out of the input, so that the two are not
// counted twice.
func usageOf(u *tokenUsage) *event.Usage {
	if u == nil {
		return nil
	}
	count := func(n *int64) *int64 {
		if n == nil || *n < 0 {
			return nil
		}
		return n
	}
	out := &event.Usage{
		Input: count(u.Input), Output: count(u.Output), CacheRead: count(u.Cached),
		CacheWrite: count(u.CacheWrite), Reasoning: count(u.Reasoning), Total: count(u.Total),
	}
	if out.Input != nil && out.CacheRead != nil {
		uncached := max(0, *out.Input-*out.CacheRead)
		out.Input = &uncached
	}
	return out
}

func providerData(p payload, kind event.Kind) map[string]any {
	data := map[string]any{}
	set := func(key, value string) {
		if value != "" {
			data[key] = value
		}
	}
	set("hook_event_name", p.HookEventName)
	set("permission_mode", p.PermissionMode)
	set("cwd", p.Cwd)
	set("transcript_path", p.TranscriptPath)
	switch kind {
	case event.SessionStarted:
		set("source", p.Source)
	case event.SessionEnded:
		set("reason", p.Reason)
	case event.ContextCompacted:
		set("trigger", p.Trigger)
		set("phase", strings.ToLower(strings.TrimSuffix(p.HookEventName, "Compact")))
	case event.ModelRequested, event.ModelCompleted:
		set("request_kind", p.Kind)
		if p.AttemptNumber > 0 {
			data["attempt"] = p.AttemptNumber
		}
	}
	return data
}

func tool(p payload) *event.Tool {
	t := &event.Tool{Name: p.ToolName, Category: categories[p.ToolName]}
	if t.Name == "" {
		t.Name = "unknown"
	}
	if strings.HasPrefix(t.Name, collaboration) {
		t.Category = event.Agent
	}
	// A field of the wrong type only loses the target.
	var in struct {
		Command string `json:"command"`
		Path    string `json:"path"`
		URL     string `json:"url"`
	}
	_ = json.Unmarshal(p.ToolInput, &in)

	if rest, ok := strings.CutPrefix(p.ToolName, "mcp__"); ok {
		server, name, _ := strings.Cut(rest, "__")
		t.Category = event.MCP
		t.MCPServer = event.NullString(server)
		if server != "" && name != "" {
			t.Target = event.NullString(server + "/" + name)
		}
		return t
	}
	switch t.Category {
	case event.Shell:
		t.Target = event.NullString(in.Command)
	case event.FileWrite:
		if files, _ := readPatch(in.Command); len(files) > 0 {
			t.Target = event.NullString(files[0])
		}
	case "":
		t.Category = event.Other
		if u, err := url.Parse(in.URL); err == nil && u.Hostname() != "" {
			t.Target = event.NullString(u.Hostname())
		}
	}
	return t
}

// patchFile starts a file's section in an apply_patch patch.
var patchFile = []string{"*** Add File: ", "*** Update File: ", "*** Delete File: ", "*** Move to: "}

// readPatch returns the files an apply_patch patch touches and the lines it
// adds.
func readPatch(patch string) (files []string, added string) {
	var b strings.Builder
	inPatch := false
	for line := range strings.SplitSeq(patch, "\n") {
		line = strings.TrimSuffix(line, "\r")
		for _, marker := range patchFile {
			if name, ok := strings.CutPrefix(line, marker); ok && name != "" {
				files, inPatch = append(files, strings.TrimSpace(name)), true
			}
		}
		if text, ok := strings.CutPrefix(line, "+"); ok && inPatch {
			b.WriteString(text + "\n")
		}
	}
	return files, b.String()
}
