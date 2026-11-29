package claude

import "github.com/aptnrg007/AgentPulse/internal/provider"

// Capabilities does not yet differ between versions. See
// docs/claude-integration.md for what was observed.
func (Adapter) Capabilities(string) []provider.Capability {
	yes := func(name, note string) provider.Capability {
		return provider.Capability{Name: name, Support: provider.Yes, Note: note}
	}
	return []provider.Capability{
		yes(provider.Prompts, ""),
		yes(provider.ToolEvents, ""),
		yes(provider.ToolOutput, "scanned for secrets, never stored"),
		yes(provider.FileOperations, ""),
		yes(provider.PermissionRequests, ""),
		{Name: provider.PermissionDecisions, Support: provider.Partial,
			Note: "from telemetry; a manual denial has not been observed"},
		{Name: provider.ModelEvents, Support: provider.No, Note: "model requests arrive as telemetry, not events"},
		yes(provider.TokenUsage, "needs `install claude --usage` and a running `serve`"),
		yes(provider.ReportedCost, "Claude Code's own estimate, with usage"),
		yes(provider.Subagents, ""),
		yes(provider.SessionEnd, ""),
		{Name: provider.Compaction, Support: provider.Partial, Note: "documented, not yet observed"},
		{Name: provider.PromptBlocking, Support: provider.Partial,
			Note: "blocking and warning follow the documentation; not yet proven on an install"},
	}
}
