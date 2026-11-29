package server

import (
	"encoding/json"
	"mime"
	"net/http"

	"github.com/aptnrg007/AgentPulse/internal/config"
)

type settingsResponse struct {
	CapturePrompts bool `json:"capture_prompts"`
	// Warning is set when config.toml cannot be read.
	Warning string `json:"warning,omitempty"`
}

func (a *API) settings(*http.Request) (any, error) {
	cfg, err := config.Load(a.Home)
	out := settingsResponse{CapturePrompts: cfg.Capture.Prompts}
	if err != nil {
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
	var in struct {
		CapturePrompts *bool `json:"capture_prompts"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil || in.CapturePrompts == nil {
		reply(http.StatusBadRequest, errorResponse{`send {"capture_prompts": true or false}`})
		return
	}
	if err := config.SetCapturePrompts(a.Home, *in.CapturePrompts); err != nil {
		a.Log.Warn("setting not changed", "error", err.Error())
		reply(http.StatusConflict, errorResponse{err.Error()})
		return
	}
	a.Log.Info("capture.prompts changed from the dashboard", "capture_prompts", *in.CapturePrompts)
	v, _ := a.settings(r)
	reply(http.StatusOK, v)
}
