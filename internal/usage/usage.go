// Package usage holds token and cost data. Costs are estimates, never billing.
package usage

import (
	"strings"
	"time"
)

// APIRequest is one model request.
type APIRequest struct {
	RequestID string
	SessionID string // as in events: <provider>:<id>
	Time      time.Time
	PromptID  string
	AgentID   string
	Model     string
	// QuerySource says what asked: the main thread, a subagent or a background task.
	QuerySource string
	// Speed is "normal" or "fast", which is priced differently.
	Speed string

	InputTokens, OutputTokens, CacheReadTokens int64
	// CacheWriteTokens is the total; the split by lifetime sets the price.
	CacheWriteTokens, CacheWrite5mTokens, CacheWrite1hTokens int64
	// ReasoningTokens is nil if not reported. It may be part of OutputTokens.
	ReasoningTokens *int64
	// Source is where it was reported: "otel", the default, or "hook".
	Source string

	// ReportedCostUSD is the provider's own estimate, nil if it gave none.
	ReportedCostUSD *float64
	DurationMS      int64
}

// Provider is the agent that made the request, from its session ID.
func (r APIRequest) Provider() string {
	provider, _, _ := strings.Cut(r.SessionID, ":")
	return provider
}
