package claude

import "testing"

func TestClaudeVersion(t *testing.T) {
	for _, tt := range []struct{ execPath, aiAgent, want string }{
		{"/x/claude/versions/2.1.332", "", "2.1.332"},
		{"/usr/bin/claude", "claude-code_2-1-301_agent", "2.1.301"},
		{"", "something-else", ""},
	} {
		env := map[string]string{"CLAUDE_CODE_EXECPATH": tt.execPath, "AI_AGENT": tt.aiAgent}
		if got := (Adapter{}).Version(func(k string) string { return env[k] }); got != tt.want {
			t.Errorf("%+v: got %q", tt, got)
		}
	}
}
