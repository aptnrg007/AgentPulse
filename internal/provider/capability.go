package provider

// Support says how much of something an agent reports.
type Support string

// The levels. Partial and No come with a note saying what is missing.
const (
	Yes     Support = "yes"
	Partial Support = "partial"
	No      Support = "no"
)

// The capabilities. Every provider declares each one: nothing is assumed from
// what another agent can do.
const (
	Prompts             = "prompts"
	ToolEvents          = "tool_events"
	ToolOutput          = "tool_output"
	ToolOutcomes        = "tool_outcomes"
	FileOperations      = "file_operations"
	PermissionRequests  = "permission_requests"
	PermissionDecisions = "permission_decisions"
	ModelEvents         = "model_events"
	TokenUsage          = "token_usage"
	ReportedCost        = "reported_cost"
	Subagents           = "subagents"
	SessionEnd          = "session_end"
	Compaction          = "compaction"
	PromptBlocking      = "prompt_blocking"
)

// CapabilityNames lists them in the order they are shown.
var CapabilityNames = []string{
	Prompts, ToolEvents, ToolOutput, ToolOutcomes, FileOperations, PermissionRequests, PermissionDecisions,
	ModelEvents, TokenUsage, ReportedCost, Subagents, SessionEnd, Compaction, PromptBlocking,
}

// Capability is one thing an agent does or does not report.
type Capability struct {
	Name    string  `json:"name"`
	Support Support `json:"support"`
	Note    string  `json:"note,omitempty"`
}

// Info describes a provider to the CLI and the API.
type Info struct {
	ID           string       `json:"id"`
	Command      string       `json:"command"`
	Name         string       `json:"name"`
	Capabilities []Capability `json:"capabilities"`
}

// Describe reports what p declares for its newest tested version.
func Describe(p Provider) Info {
	return Info{ID: p.ID(), Command: p.Command(), Name: p.Name(), Capabilities: p.Capabilities("")}
}
