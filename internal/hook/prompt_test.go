package hook

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/aptnrg007/AgentPulse/internal/event"
	"github.com/aptnrg007/AgentPulse/internal/policy"
	"github.com/aptnrg007/AgentPulse/internal/provider/claude"
	"github.com/aptnrg007/AgentPulse/internal/store"
)

func reply(t *testing.T, payload string) string {
	t.Helper()
	var out strings.Builder
	Run(context.Background(), claude.Adapter{}, strings.NewReader(payload), &out)
	return out.String()
}

func promptPayload(prompt string) string {
	quoted, _ := json.Marshal(prompt)
	return `{"session_id":"s1","prompt_id":"p1","hook_event_name":"UserPromptSubmit","prompt":` + string(quoted) + `}`
}

func TestPromptPolicy(t *testing.T) {
	key := "AKIA" + "IOSFODNN7EXAMPLE"
	secret := promptPayload("use " + key + " please")
	tests := []struct {
		name    string
		policy  string // contents of policy.toml
		payload string
		want    string // a part of stdout; "" means silent
		action  string
	}{
		{"default", "", secret, "", ""},
		{"skip", `prompts = "skip"`, secret, "", ""},
		{"warn", `prompts = "warn"`, secret, `{"systemMessage":"AgentPulse warning about your prompt: ` +
			`it appears to contain a secret (aws access key)."}`, "warned"},
		{"block", `prompts = "block"`, secret, `"decision":"block"`, "blocked"},
		{"block, nothing found", `prompts = "block"`, promptPayload("fix the tests"), "", ""},
		{"broken policy", `prompts = "blok"`, secret, "", ""},
		{"written by the agent", `prompts = "block"`, promptPayload("<agent-message from=x> " + key), "", ""},
		{"not a prompt", `prompts = "block"`, `{"session_id":"s1","hook_event_name":"PreToolUse","tool_name":"Bash",` +
			`"tool_use_id":"t","tool_input":{"command":"echo ` + key + `"}}`, "", ""},
		{"too large to keep", `prompts = "block"`, promptPayload(key + strings.Repeat(" filler", 400)),
			`"decision":"block"`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := newHome(t, "[hook]\ndeadline_ms = 5000\nmax_stdin_bytes = 1000\n")
			if tt.policy != "" {
				if err := os.WriteFile(policy.Path(home), []byte(tt.policy), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			out := reply(t, tt.payload)
			if (tt.want == "") != (out == "") || !strings.Contains(out, tt.want) {
				t.Fatalf("stdout = %q, want %q", out, tt.want)
			}
			if out != "" && (!json.Valid([]byte(out)) || strings.Contains(out, key[4:])) {
				t.Errorf("stdout is not JSON or quotes the secret: %s", out)
			}
			if tt.action == "" {
				return
			}
			got := events(t, home)
			if len(got) != 1 || got[0].ProviderData["policy_action"] != tt.action {
				t.Fatalf("events = %+v", got)
			}
		})
	}
}

// A blocked prompt is recorded and counted apart, even if the next prompt is
// given the same ID.
func TestBlockedPrompt(t *testing.T) {
	home := newHome(t, "[hook]\ndeadline_ms = 5000\n")
	if err := policy.Save(home, policy.Policy{Prompts: policy.Block}); err != nil {
		t.Fatal(err)
	}
	if out := reply(t, promptPayload("password=letmein-now")); !strings.Contains(out, `"suppressOriginalPrompt":true`) {
		t.Fatalf("stdout = %q", out)
	}
	if out := reply(t, promptPayload("never mind")); out != "" {
		t.Fatalf("stdout = %q", out)
	}

	db, err := store.Open(context.Background(), home+"/"+store.DBFile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	session, err := db.GetSession(context.Background(), "claude_code:s1", store.SessionFilter{})
	if err != nil || session.PromptCount != 1 {
		t.Errorf("prompts = %d %v, want 1", session.PromptCount, err)
	}
	all := events(t, home)
	rows := event.Timeline(all)
	if len(all) != 2 || rows[0].Status != "blocked" || rows[1].Status != "" ||
		strings.Contains(all[0].Content.Prompt, "letmein") {
		t.Errorf("events = %+v", all)
	}
	findings, err := db.ListFindings(context.Background(), store.FindingFilter{})
	if err != nil || len(findings) != 1 || findings[0].Outcome != "blocked" {
		t.Errorf("findings = %+v %v", findings, err)
	}
}

// The reply is sent even when the database cannot take the event.
func TestBlockDoesNotDependOnTheDatabase(t *testing.T) {
	home := newHome(t, "[hook]\ndeadline_ms = 5000\n")
	if err := policy.Save(home, policy.Policy{Prompts: policy.Block}); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(home+"/"+store.DBFile, 0o700); err != nil {
		t.Fatal(err)
	}
	if out := reply(t, promptPayload("password=letmein-now")); !strings.Contains(out, `"decision":"block"`) {
		t.Errorf("stdout = %q", out)
	}
	if s := spooled(t, home); !strings.Contains(s, "blocked") || strings.Contains(s, "letmein") {
		t.Errorf("spool = %s", s)
	}
}

func TestNotices(t *testing.T) {
	bash := func(event, command string) string {
		return `{"session_id":"s1","hook_event_name":"` + event + `","tool_name":"Bash","tool_use_id":"t",` +
			`"tool_input":{"command":"` + command + `"},"cwd":"/w"}`
	}
	const dangerous = "rm -rf /"
	key := "AKIA" + "IOSFODNN7EXAMPLE"
	for _, tt := range []struct {
		name, policy, payload string
		want                  string // a part of stdout; "" means silent
	}{
		{"off by default", "", bash("PreToolUse", dangerous), ""},
		{"prompt policy alone", `prompts = "block"`, bash("PreToolUse", dangerous), ""},
		{"before a dangerous call", "notices = true", bash("PreToolUse", dangerous), `{"systemMessage":"AgentPulse noticed: `},
		{"not again afterwards", "notices = true", bash("PostToolUse", dangerous), ""},
		{"nothing found", "notices = true", bash("PreToolUse", "ls"), ""},
		{"only medium", "notices = true", promptPayload("password=letmein-now"), ""},
		{"secret in a prompt", "notices = true", promptPayload("use " + key), "secret.exposed (high)"},
		{"the policy's message only", "notices = true\nprompts = \"block\"", promptPayload("use " + key), `"decision":"block"`},
		{"written by the agent", "notices = true", promptPayload("<agent-message from=x> " + key), ""},
		{"broken policy", "notices = maybe", bash("PreToolUse", dangerous), ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home := newHome(t, "[hook]\ndeadline_ms = 5000\n")
			if tt.policy != "" {
				if err := os.WriteFile(policy.Path(home), []byte(tt.policy), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			out := reply(t, tt.payload)
			if (tt.want == "") != (out == "") || !strings.Contains(out, tt.want) {
				t.Fatalf("stdout = %q, want %q", out, tt.want)
			}
			if out == "" {
				return
			}
			var fields map[string]any
			if err := json.Unmarshal([]byte(out), &fields); err != nil {
				t.Fatalf("not one JSON object: %q", out)
			}
			// A notice never decides anything, and quotes nothing.
			if strings.Contains(out, "noticed") && (len(fields) != 1 || fields["systemMessage"] == nil) {
				t.Errorf("a notice with more than a message: %s", out)
			}
			if strings.Contains(out, "rm -rf") || strings.Contains(out, key[4:]) {
				t.Errorf("quotes the payload: %s", out)
			}
		})
	}
}
