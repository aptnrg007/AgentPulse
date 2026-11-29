// Package registry lists the providers AgentPulse supports.
package registry

import (
	"slices"

	"github.com/aptnrg007/AgentPulse/internal/provider"
	"github.com/aptnrg007/AgentPulse/internal/provider/claude"
	"github.com/aptnrg007/AgentPulse/internal/provider/codex"
)

// All returns the providers, the first being the one to assume when nothing
// says otherwise.
func All() []provider.Provider {
	return []provider.Provider{claude.Adapter{}, codex.Adapter{}}
}

// ByCommand finds a provider by its command-line name.
func ByCommand(name string) (provider.Provider, bool) {
	all := All()
	i := slices.IndexFunc(all, func(p provider.Provider) bool { return p.Command() == name })
	if i < 0 {
		return nil, false
	}
	return all[i], true
}
