package claude

import "github.com/aptnrg007/AgentPulse/internal/provider"

// Salvage rebuilds a payload that was too large to keep whole. Claude Code
// writes tool_use_id and duration_ms after the large tool_response.
func Salvage(head, tail []byte) ([]byte, error) { return provider.Salvage(head, tail) }
