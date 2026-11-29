package server

import (
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"slices"

	"github.com/aptnrg007/AgentPulse/internal/config"
	"github.com/aptnrg007/AgentPulse/internal/policy"
	"github.com/aptnrg007/AgentPulse/internal/provider"
	"github.com/aptnrg007/AgentPulse/internal/provider/registry"
)

type settingsResponse struct {
	CapturePrompts bool        `json:"capture_prompts"`
	PromptPolicy   policy.Mode `json:"prompt_policy"`
	Notices        bool        `json:"notices"`
	// PolicyAgents are the agents whose prompts can be warned about or blocked.
	PolicyAgents []string `json:"policy_agents"`
	// Warning is set when a settings file cannot be read.
	Warning string `json:"warning,omitempty"`
}

func (a *API) settings(*http.Request) (any, error) {
	cfg, configErr := config.Load(a.Home)
	p, policyErr := policy.Load(a.Home)
	out := settingsResponse{CapturePrompts: cfg.Capture.Prompts, PromptPolicy: p.Prompts, Notices: p.Notices, PolicyAgents: []string{}}
	for _, agent := range registry.All() {
		if _, ok := agent.(provider.PromptEnforcer); ok {
			out.PolicyAgents = append(out.PolicyAgents, agent.Name())
		}
	}
	if err := errors.Join(configErr, policyErr); err != nil {
		out.Warning = err.Error()
	}
	return out, nil
}

// saveSettings is the only request that changes anything. The token cookie
// alone must not be enough: a page on another port of this host is "same site"
// and would send it. So the request must be JSON, which such a page cannot send
// without asking first and being refused, and any Origin must be our own.
func (a *API) saveSettings(w http.ResponseWriter, r *http.Request) {
	reply := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if err := json.NewEncoder(w).Encode(v); err != nil {
			a.Log.Warn("response not written", "error", err.Error())
		}
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
		reply(http.StatusForbidden, errorResponse{"request from another origin"})
		return
	}
	if kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || kind != "application/json" {
		reply(http.StatusUnsupportedMediaType, errorResponse{"send application/json"})
		return
	}
	// Only what is named is changed.
	var in struct {
		CapturePrompts *bool        `json:"capture_prompts"`
		PromptPolicy   *policy.Mode `json:"prompt_policy"`
		Notices        *bool        `json:"notices"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10))
	dec.DisallowUnknownFields()
	err := dec.Decode(&in)
	named := 0
	for _, set := range []bool{in.CapturePrompts != nil, in.PromptPolicy != nil, in.Notices != nil} {
		if set {
			named++
		}
	}
	switch {
	case err != nil || named != 1:
		reply(http.StatusBadRequest, errorResponse{`send one of "capture_prompts", "prompt_policy" or "notices"`})
		return
	case in.PromptPolicy != nil && !slices.Contains(policy.Modes, *in.PromptPolicy):
		reply(http.StatusBadRequest, errorResponse{"prompt_policy must be skip, warn or block"})
		return
	case in.CapturePrompts != nil:
		err = config.SetCapturePrompts(a.Home, *in.CapturePrompts)
	default:
		// A broken file is not replaced from here: it would switch the other
		// setting off without a word.
		var p policy.Policy
		if p, err = policy.Load(a.Home); err == nil {
			if in.PromptPolicy != nil {
				p.Prompts = *in.PromptPolicy
			}
			if in.Notices != nil {
				p.Notices = *in.Notices
			}
			err = policy.Save(a.Home, p)
		}
	}
	if err != nil {
		a.Log.Warn("setting not changed", "error", err.Error())
		reply(http.StatusConflict, errorResponse{err.Error()})
		return
	}
	v, _ := a.settings(r)
	if now, ok := v.(settingsResponse); ok {
		a.Log.Info("setting changed from the dashboard", "capture_prompts", now.CapturePrompts,
			"prompt_policy", string(now.PromptPolicy), "notices", now.Notices)
	}
	reply(http.StatusOK, v)
}
