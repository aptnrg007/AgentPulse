// Package usage holds token and cost data. Costs are estimates, never billing.
package usage

import "time"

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

	// ReportedCostUSD is the provider's own estimate, nil if it gave none.
	ReportedCostUSD *float64
	DurationMS      int64
}
