package store

import (
	"encoding/json"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/event"
)

// sessionJSON is a session as the CLI and API write it. Unknown values are
// omitted.
type sessionJSON struct {
	ID             string     `json:"id"`
	Provider       string     `json:"provider"`
	Project        string     `json:"project,omitempty"`
	ProjectRoot    string     `json:"project_root,omitempty"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	EndedAt        *time.Time `json:"ended_at,omitempty"`
	LastEventAt    time.Time  `json:"last_event_at"`
	EndReason      string     `json:"end_reason,omitempty"`
	Status         string     `json:"status"`
	Model          string     `json:"model,omitempty"`
	ModelVendor    string     `json:"model_vendor,omitempty"`
	Cwd            string     `json:"cwd,omitempty"`
	TranscriptPath string     `json:"transcript_path,omitempty"`
	GitRoot        string     `json:"git_root,omitempty"`
	GitHeadStart   string     `json:"git_head_start,omitempty"`
	GitHeadEnd     string     `json:"git_head_end,omitempty"`
	Prompts        int        `json:"prompts"`
	Tools          int        `json:"tools"`
	Errors         int        `json:"errors"`
}

// MarshalJSON implements json.Marshaler.
func (s Session) MarshalJSON() ([]byte, error) {
	at := func(t time.Time) *time.Time {
		if t.IsZero() {
			return nil
		}
		return &t
	}
	return json.Marshal(sessionJSON{
		ID: s.ID, Provider: s.Provider, Project: s.ProjectName, ProjectRoot: s.ProjectRoot,
		StartedAt: at(s.StartedAt), EndedAt: at(s.EndedAt), LastEventAt: s.LastEventAt,
		EndReason: s.EndReason, Status: s.Status, Model: s.Model, ModelVendor: event.Vendor(s.Model), Cwd: s.Cwd,
		TranscriptPath: s.TranscriptPath,
		GitRoot:        s.GitRoot, GitHeadStart: s.GitHeadStart, GitHeadEnd: s.GitHeadEnd, Prompts: s.PromptCount, Tools: s.ToolCount, Errors: s.ErrorCount,
	})
}
