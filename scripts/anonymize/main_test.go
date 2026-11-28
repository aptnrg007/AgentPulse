package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func assertContains(t *testing.T, got string, wants, nots []string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q in:\n%s", w, got)
		}
	}
	for _, n := range nots {
		if strings.Contains(strings.ToLower(got), strings.ToLower(n)) {
			t.Errorf("leaked %q in:\n%s", n, got)
		}
	}
}

func TestHooks(t *testing.T) {
	raw, out := t.TempDir(), t.TempDir()
	write(t, filepath.Join(raw, "UserPromptSubmit", "1.json"), `{"received_at":"2026-01-01T00:00:01Z",
		"claude_version":"2.1.332","payload":{"hook_event_name":"UserPromptSubmit",
		"session_id":"abc-123","cwd":"/home/jdoe/work","prompt":"my topsecret plan\nline two",
		"transcript_path":"/x/-home-JDoe-work/t.jsonl","unheard_of_field":"sensitive"}}`)
	write(t, filepath.Join(raw, "PostToolUse", "2.json"), `{"received_at":"2026-01-01T00:00:02Z",
		"claude_version":"2.1.332","payload":{"hook_event_name":"PostToolUse","tool_name":"Read",
		"duration_ms":7,"tool_input":{"file_path":"/home/jdoe/work/a.go"},
		"tool_response":{"type":"text","file":{"content":"package secretive","numLines":1},
		"structuredPatch":[{"lines":["+added words"]}],"error":"Exit code 2\nboom"}}}`)
	write(t, filepath.Join(raw, "UserPromptSubmit", "3.json"), `{"received_at":"2026-01-01T00:00:03Z",
		"claude_version":"2.1.332","payload":{"prompt":"<agent-message from=\"a1\">hidden</agent-message>"}}`)
	write(t, filepath.Join(raw, "unknown", "4.json"), `{"received_at":"2026-01-01T00:00:04Z",
		"claude_version":null,"payload":"jdoe garbage"}`)
	write(t, filepath.Join(raw, "otel", "5.json"), `{}`)
	write(t, filepath.Join(raw, "Stop", "6.json"), `{"received_at":"2026-01-01T00:00:05Z",
		"claude_version":"2.1.332","payload":{"hook_event_name":"Stop","session_id":"off-script-1"}}`)

	a := newAnonymizer("/home/jdoe", "jdoe", "jdoe-laptop")
	a.skip = []string{"off-script"}
	if err := a.hooks(raw, out); err != nil {
		t.Fatal(err)
	}

	leaks := []string{"jdoe", "topsecret", "secretive", "sensitive", "added words", "boom", "hidden", "garbage"}
	prompt := read(t, filepath.Join(out, "2.1.332", "UserPromptSubmit", "01.json"))
	assertContains(t, prompt, []string{
		`"session_id": "abc-123"`, `"cwd": "/home/user/work"`, `-home-user-work`,
		`"prompt": "lorem ipsum dolor\nsit amet\n`, "AKIAIOSFODNN7EXAMPLE", "ghp_FAKE", "PRIVATE KEY",
	}, leaks)

	tool := read(t, filepath.Join(out, "2.1.332", "PostToolUse", "01.json"))
	assertContains(t, tool, []string{
		`"tool_name": "Read"`, `"duration_ms": 7`, `"/home/user/work/a.go"`, `"+lorem`,
		`"Exit code 2\n`, `lorem ipsum dolor\nAKIA`,
	}, leaks)

	injected := read(t, filepath.Join(out, "2.1.332", "UserPromptSubmit", "02.json"))
	assertContains(t, injected, []string{`<agent-message from=\"a1\">lorem`}, append(leaks, "AKIA"))

	if _, err := os.Stat(filepath.Join(out, "2.1.332", "Stop")); !os.IsNotExist(err) {
		t.Errorf("skipped session was written: %v", err)
	}

	assertContains(t, read(t, filepath.Join(out, "unknown", "unknown", "01.json")), []string{"lorem"}, leaks)
	if _, err := os.Stat(filepath.Join(out, "unknown", "otel")); !os.IsNotExist(err) {
		t.Errorf("otel samples must not be treated as hook recordings: %v", err)
	}
}

func TestOTel(t *testing.T) {
	raw, out := t.TempDir(), t.TempDir()
	attr := func(k, v string) string { return `{"key":"` + k + `","value":{"stringValue":"` + v + `"}}` }
	write(t, filepath.Join(raw, "otel", "9-0001-logs.json"), `{"resourceLogs":[{"scopeLogs":[{"logRecords":[{
		"timeUnixNano":"1795850047738000000","body":{"stringValue":"claude_code.api_request"},"attributes":[`+
		attr("user.email", "jdoe@corp.test")+","+attr("organization.id", "org-real")+","+
		attr("session.id", "abc-123")+","+attr("prompt_length", "290")+","+
		attr("new.attribute", "sensitive")+
		`,{"key":"list","value":{"arrayValue":{"values":[{"stringValue":"nested secret"}]}}}]}]}]}]}`)

	if err := newAnonymizer("/home/jdoe", "jdoe", "box").otel(raw, out, []string{"9-0001-logs.json"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, read(t, filepath.Join(out, "otel", "01-logs.json")),
		[]string{"claude_code.api_request", "user@example.com", "abc-123", `"290"`, "1795850047738000000"},
		[]string{"jdoe", "org-real", "sensitive", "nested secret"})
}
