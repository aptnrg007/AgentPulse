package server

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/aptnrg007/AgentPulse/internal/policy"
)

func TestSettings(t *testing.T) {
	_, get, base := apiServer(t)
	var got settingsResponse
	if code := get("/api/settings", &got); code != 200 || !got.CapturePrompts {
		t.Fatalf("default: %d %+v", code, got)
	}

	host := strings.TrimPrefix(base, "http://")
	_, port, _ := strings.Cut(host, ":")
	send := func(headers map[string]string, body string) int {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, base+"/api/settings", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		_, _ = io.Copy(io.Discard, res.Body)
		return res.StatusCode
	}
	cookie := "agentpulse_" + port + "=" + token
	own := map[string]string{"Cookie": cookie, "Origin": base, "Content-Type": "application/json"}
	with := func(key, value string) map[string]string {
		out := map[string]string{}
		for k, v := range own {
			out[k] = v
		}
		out[key] = value
		return out
	}
	const off = `{"capture_prompts":false}`
	for name, tt := range map[string]struct {
		headers map[string]string
		body    string
		want    int
	}{
		"no token":          {map[string]string{"Content-Type": "application/json"}, off, 401},
		"another local app": {with("Origin", "http://127.0.0.1:3000"), off, 403},
		"a web page":        {with("Origin", "https://example.com"), off, 403},
		"a form post":       {with("Content-Type", "text/plain"), off, 415},
		"nothing to set":    {own, `{}`, 400},
		"another setting":   {own, `{"capture_prompts":false,"tool_inputs":true}`, 400},
		"too large":         {own, `{"capture_prompts":false` + strings.Repeat(" ", 2000) + `}`, 400},
	} {
		if code := send(tt.headers, tt.body); code != tt.want {
			t.Errorf("%s: %d, want %d", name, code, tt.want)
		}
	}
	if get("/api/settings", &got); !got.CapturePrompts {
		t.Fatal("a refused request changed the setting")
	}

	if code := send(own, off); code != 200 {
		t.Fatalf("dashboard: %d", code)
	}
	if get("/api/settings", &got); got.CapturePrompts {
		t.Error("not turned off")
	}
	// A command-line client sends the token and no Origin.
	if code := send(map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/json"},
		`{"capture_prompts":true}`); code != 200 {
		t.Errorf("bearer: %d", code)
	}
}

func TestSettingsPolicy(t *testing.T) {
	_, get, base := apiServer(t)
	var got settingsResponse
	if code := get("/api/settings", &got); code != 200 || got.PromptPolicy != policy.Skip ||
		!slices.Contains(got.PolicyAgents, "Claude Code") {
		t.Fatalf("default: %d %+v", code, got)
	}
	for _, mode := range []policy.Mode{policy.Block, policy.Warn, policy.Skip} {
		req, err := http.NewRequest(http.MethodPost, base+"/api/settings",
			strings.NewReader(`{"prompt_policy":"`+string(mode)+`"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if get("/api/settings", &got); res.StatusCode != 200 || got.PromptPolicy != mode || !got.CapturePrompts || got.Notices {
			t.Errorf("%s: %d %+v", mode, res.StatusCode, got)
		}
	}

	// Notices and the prompt mode do not undo each other.
	for _, body := range []string{`{"notices":true}`, `{"prompt_policy":"warn"}`} {
		req, err := http.NewRequest(http.MethodPost, base+"/api/settings", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
	}
	if get("/api/settings", &got); !got.Notices || got.PromptPolicy != policy.Warn {
		t.Errorf("%+v", got)
	}
}
