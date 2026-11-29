// Package claude adapts Claude Code's hook payloads to event envelopes.
package claude

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/event"
)

// Provider is the provider name in envelopes.
const Provider = "claude_code"

// TestedVersion is the newest Claude Code version with recorded fixtures.
const TestedVersion = "2.1.332"

// payload holds the fields AgentPulse reads. Others are ignored.
type payload struct {
	HookEventName  string `json:"hook_event_name"`
	SessionID      string `json:"session_id"`
	PromptID       string `json:"prompt_id"`
	TranscriptPath string `json:"transcript_path"`
	Cwd            string `json:"cwd"`
	PermissionMode string `json:"permission_mode"`
	AgentID        string `json:"agent_id"`
	AgentType      string `json:"agent_type"`

	ToolName     string          `json:"tool_name"`
	ToolUseID    string          `json:"tool_use_id"`
	ToolInput    json.RawMessage `json:"tool_input"`
	ToolResponse json.RawMessage `json:"tool_response"`
	DurationMS   *int64          `json:"duration_ms"`
	Error        string          `json:"error"`
	IsInterrupt  bool            `json:"is_interrupt"`

	Prompt           string `json:"prompt"`
	Model            string `json:"model"`
	Source           string `json:"source"`
	Reason           string `json:"reason"`
	Trigger          string `json:"trigger"`
	NotificationType string `json:"notification_type"`
}

// toolInput holds the input fields that can name a target.
type toolInput struct {
	FilePath     string `json:"file_path"`
	NotebookPath string `json:"notebook_path"`
	Command      string `json:"command"`
	Pattern      string `json:"pattern"`
	URL          string `json:"url"`
}

var kinds = map[string]event.Kind{
	"SessionStart":       event.SessionStarted,
	"SessionEnd":         event.SessionEnded,
	"UserPromptSubmit":   event.PromptSubmitted,
	"PreToolUse":         event.ToolStarted,
	"PostToolUse":        event.ToolCompleted,
	"PostToolUseFailure": event.ToolFailed,
	"PermissionRequest":  event.PermissionRequested,
	"PermissionDenied":   event.PermissionDenied,
	"SubagentStart":      event.AgentStarted,
	"SubagentStop":       event.AgentStopped,
	"Stop":               event.TurnCompleted,
	"StopFailure":        event.TurnFailed,
	"PreCompact":         event.ContextCompacted,
	"PostCompact":        event.ContextCompacted,
	"Notification":       event.Notification,
}

var categories = map[string]event.Category{
	"Bash": event.Shell, "Read": event.FileRead,
	"Write": event.FileWrite, "Edit": event.FileWrite,
	"MultiEdit": event.FileWrite, "NotebookEdit": event.FileWrite,
	"Grep": event.Search, "Glob": event.Search,
	"WebFetch": event.Web, "WebSearch": event.Web,
	"Task": event.Agent, "Agent": event.Agent,
	"TaskCreate": event.Task, "TaskGet": event.Task, "TaskList": event.Task,
	"TaskUpdate": event.Task, "TaskOutput": event.Task, "TaskStop": event.Task,
	"TodoWrite": event.Task,
}

var (
	exitCode = regexp.MustCompile(`^Exit code (\d{1,3})\b`)
	// errorType is the shape of an error class, as opposed to a message.
	errorType = regexp.MustCompile(`^[a-z][a-z_]{0,39}$`)
)

// injectedPrefix starts a prompt that Claude Code wrote itself, when a subagent
// reports back.
const injectedPrefix = "<agent-message "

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
		Correlation: event.Correlation{
			PromptID:  event.NullString(p.PromptID),
			ToolUseID: event.NullString(p.ToolUseID),
			AgentID:   event.NullString(p.AgentID),
			AgentType: event.NullString(p.AgentType),
		},
		Privacy:      event.Privacy{DetectorHits: []event.DetectorHit{}},
		ProviderData: providerData(p, kind),
	}

	// The natural key, if any, that makes a replayed event land on itself.
	key := ""
	switch kind {
	case event.ToolStarted, event.ToolCompleted, event.ToolFailed,
		event.PermissionRequested, event.PermissionDenied:
		key = p.ToolUseID
		e.Tool = tool(p)
		if len(p.ToolInput) > 0 && string(p.ToolInput) != "null" {
			e.Content = &event.Content{ToolInput: p.ToolInput}
		}
	case event.PromptSubmitted:
		if p.Prompt != "" {
			e.Content = &event.Content{Prompt: p.Prompt}
		}
		// An injected prompt reuses the prompt_id of the real one.
		if strings.HasPrefix(p.Prompt, injectedPrefix) {
			e.ProviderData["injected"] = true
		} else {
			key = p.PromptID
		}
	}

	if kind == event.SessionStarted {
		e.Model = event.NewModel(p.Model)
	}
	switch kind {
	case event.ToolCompleted:
		e.Outcome = &event.Outcome{Status: event.OK, DurationMS: duration(p)}
		e.Output = p.ToolResponse
	case event.ToolFailed:
		e.Outcome = &event.Outcome{Status: event.Failed, DurationMS: duration(p), Error: toolError(p)}
		e.Output = []byte(p.Error)
	case event.TurnCompleted:
		e.Outcome = &event.Outcome{Status: event.OK}
	case event.TurnFailed:
		e.Outcome = &event.Outcome{Status: event.Failed}
		if errorType.MatchString(p.Error) {
			e.Outcome.Error = event.NullString(p.Error)
		}
	}

	if key != "" {
		e.ID = event.DerivedID(Provider, p.SessionID, kind, key)
	} else {
		e.ID = event.TimeID(at, raw)
	}
	return e, nil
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
		set("model", p.Model)
		set("source", p.Source)
	case event.SessionEnded:
		// Only here: elsewhere `reason` can be free text.
		set("reason", p.Reason)
	case event.ContextCompacted:
		set("trigger", p.Trigger)
		set("phase", strings.ToLower(strings.TrimSuffix(p.HookEventName, "Compact")))
	case event.Notification:
		set("notification_type", p.NotificationType)
	}
	return data
}

func tool(p payload) *event.Tool {
	t := &event.Tool{Name: p.ToolName, Category: categories[p.ToolName]}
	if t.Name == "" {
		t.Name = "unknown"
	}
	// A field of the wrong type only loses the target.
	var in toolInput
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
	case event.FileRead, event.FileWrite:
		path := in.FilePath
		if path == "" {
			path = in.NotebookPath
		}
		t.Target = event.NullString(path)
	case event.Search:
		t.Target = event.NullString(in.Pattern)
	case event.Web:
		// The host only: paths and queries can carry tokens.
		if u, err := url.Parse(in.URL); err == nil {
			t.Target = event.NullString(u.Hostname())
		}
	case "":
		t.Category = event.Other
	}
	return t
}

func duration(p payload) *int64 {
	if p.DurationMS == nil || *p.DurationMS < 0 {
		return nil
	}
	return p.DurationMS
}

// toolError classifies a failure. The message itself is tool output.
func toolError(p payload) event.NullString {
	if p.IsInterrupt {
		return "interrupted"
	}
	if m := exitCode.FindStringSubmatch(p.Error); m != nil {
		return event.NullString("exit code " + m[1])
	}
	return ""
}
