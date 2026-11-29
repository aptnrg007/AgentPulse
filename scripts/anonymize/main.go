// Command anonymize turns the M0 recordings into committable fixtures.
//
// It works from an allowlist: every string is replaced with filler of the same
// length unless its key is known to hold an ID, an enum, a path or a command.
// Home directory, username and hostname are replaced everywhere. Kept commands
// and paths can still say things about you, so review the output.
//
// Usage: go run ./scripts/anonymize [-skip session,session] [-otel sample.json,sample.json]
//
// With -provider it converts what `agentpulse hook record <provider>` saved:
//
//	go run ./scripts/anonymize -provider codex -version 0.172.0 -out internal/provider/codex/testdata
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// keptHookKeys are payload keys whose string values survive anonymization.
var keptHookKeys = set(
	"agentId", "agent_id", "agent_transcript_path", "agent_type", "behavior", "command",
	"cwd", "destination", "filePath", "file_path", "hook_event_name", "level", "mode",
	"model", "notification_type", "kind", "request_id", "thread_id", "turn_id",
	"outputFile", "permission_mode", "prompt_id", "reason", "resolvedModel",
	"scratchpad_dir", "session_id", "source", "status", "subagent_type", "tool_name",
	"tool_use_id", "toolName", "transcript_path", "trigger", "type",
)

// keptOTelKeys are the OTLP attribute keys whose string values survive.
var keptOTelKeys = set(
	"agent.name", "agent.source", "agent_id", "agent_type", "classifier_verdict",
	"client_request_id", "decision", "decision_source", "decision_type", "effort",
	"error_type", "event.name", "event.timestamp", "final_model", "hook_event",
	"hook_name", "hook_source", "hook_type", "host.arch", "language", "message.uuid",
	"model", "os.type", "os.version", "permission_mode", "prompt.id", "query_source",
	"request_id", "service.name", "service.version", "session.id", "source", "speed",
	"start_type", "terminal.type", "tool_name", "tool_source", "tool_use_id", "type",
	"wsl.version",
)

// identity replaces OTLP attributes that identify the account.
var identity = map[string]string{
	"organization.id":   "00000000-0000-0000-0000-000000000000",
	"user.account_id":   "user_000000000000000000000000",
	"user.account_uuid": "00000000-0000-0000-0000-000000000000",
	"user.email":        "user@example.com",
	"user.id":           strings.Repeat("0", 64),
}

// Fake, but shaped like the real thing, for the M1.4 redaction tests.
var plantedSecrets = "\n" + "AKIA" + "IOSFODNN7EXAMPLE" +
	"\n" + "ghp_" + "FAKE00000000000000000000000000000000" +
	"\n" + "-----BEGIN RSA " + "PRIVATE KEY-----" + "\n"

var (
	// injectedTag keeps the wrapper that marks a prompt Claude Code wrote itself.
	injectedTag = regexp.MustCompile(`^<[a-z][a-z-]*( [a-z_]+="[A-Za-z0-9_-]*")*>`)
	exitCode    = regexp.MustCompile(`^Exit code \d+`)
	literal     = regexp.MustCompile(`^(-?\d+(\.\d+)?|true|false|<REDACTED>)$`)
	version     = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
	eventDir    = regexp.MustCompile(`^[A-Za-z0-9_]+$`)
)

func main() {
	home, err := os.UserHomeDir()
	if err != nil {
		fail(err)
	}
	dataDir := os.Getenv("AGENTPULSE_HOME")
	if dataDir == "" {
		dataDir = filepath.Join(home, ".agentpulse")
	}
	raw := flag.String("raw", filepath.Join(dataDir, "raw"), "recordings directory")
	out := flag.String("out", "internal/provider/claude/testdata", "fixture directory")
	otel := flag.String("otel", "", "comma-separated files in <raw>/otel to save as samples")
	skip := flag.String("skip", "", "comma-separated session ID prefixes to leave out")
	provider := flag.String("provider", "", "convert this agent's `hook record` recordings")
	agentVersion := flag.String("version", "", "with -provider, the agent's version")
	flag.Parse()

	u, err := user.Current()
	if err != nil {
		fail(err)
	}
	host, err := os.Hostname()
	if err != nil {
		fail(err)
	}
	a := newAnonymizer(home, u.Username, host)
	if *skip != "" {
		a.skip = strings.Split(*skip, ",")
	}
	if *provider != "" {
		if err := a.recorded(filepath.Join(*raw, filepath.Base(*provider)), *out, *agentVersion); err != nil {
			fail(err)
		}
		return
	}
	if err := a.hooks(*raw, *out); err != nil {
		fail(err)
	}
	if *otel != "" {
		if err := a.otel(*raw, *out, strings.Split(*otel, ",")); err != nil {
			fail(err)
		}
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "anonymize:", err)
	os.Exit(1)
}

type replacement struct {
	pattern *regexp.Regexp
	with    string
}

type anonymizer struct {
	replacements []replacement
	skip         []string // session ID prefixes
}

func (a *anonymizer) skipped(payload any) bool {
	p, _ := payload.(map[string]any)
	id, _ := p["session_id"].(string)
	return slices.ContainsFunc(a.skip, func(prefix string) bool { return strings.HasPrefix(id, prefix) })
}

func newAnonymizer(home, username, host string) *anonymizer {
	a := &anonymizer{}
	// Home goes first: it usually contains the username.
	for _, r := range [][2]string{{home, "/home/user"}, {username, "user"}, {host, "host"}} {
		if len(r[0]) >= 3 && r[0] != r[1] {
			a.replacements = append(a.replacements,
				replacement{regexp.MustCompile("(?i)" + regexp.QuoteMeta(r[0])), r[1]})
		}
	}
	return a
}

func (a *anonymizer) scrub(s string) string {
	for _, r := range a.replacements {
		s = r.pattern.ReplaceAllLiteralString(s, r.with)
	}
	return s
}

// value anonymizes a decoded hook payload. key is the nearest object key.
func (a *anonymizer) value(key string, v any) any {
	switch x := v.(type) {
	case map[string]any:
		m := make(map[string]any, len(x))
		for k, child := range x {
			m[a.scrub(k)] = a.value(k, child)
		}
		return m
	case []any:
		for i, child := range x {
			x[i] = a.value(key, child)
		}
		return x
	case string:
		switch {
		case keptHookKeys[key]:
			return a.scrub(x)
		case key == "lines" && x != "" && strings.ContainsRune("+- ", rune(x[0])):
			return x[:1] + filler(x[1:])
		case key == "error":
			code := exitCode.FindString(x)
			return code + filler(x[len(code):])
		default:
			tag := injectedTag.FindString(x)
			return a.scrub(tag) + filler(x[len(tag):])
		}
	default:
		return v
	}
}

// filler returns lorem text with as many characters as s, keeping line breaks.
func filler(s string) string {
	const lorem = "lorem ipsum dolor sit amet consectetur adipiscing elit sed do eiusmod tempor "
	var b strings.Builder
	b.Grow(utf8.RuneCountInString(s))
	i := 0
	for _, r := range s {
		if r == '\n' {
			b.WriteByte('\n')
		} else {
			b.WriteByte(lorem[i%len(lorem)])
		}
		i++
	}
	return b.String()
}

type recording struct {
	ReceivedAt    string  `json:"received_at"`
	ClaudeVersion *string `json:"claude_version"`
	Truncated     bool    `json:"truncated,omitempty"`
	Payload       any     `json:"payload"`

	event string
}

// hooks writes <out>/<version>/<event>/NN.json, replacing earlier fixtures of
// each version it writes.
func (a *anonymizer) hooks(raw, out string) error {
	files, err := filepath.Glob(filepath.Join(raw, "*", "*.json"))
	if err != nil {
		return fmt.Errorf("list recordings: %w", err)
	}
	var recs []recording
	for _, f := range files {
		event := filepath.Base(filepath.Dir(f))
		if event == "otel" || !eventDir.MatchString(event) {
			continue
		}
		var r recording
		if err := readJSON(f, &r); err != nil {
			return err
		}
		if a.skipped(r.Payload) {
			continue
		}
		r.event = event
		recs = append(recs, r)
	}
	if len(recs) == 0 {
		return fmt.Errorf("no recordings under %s", raw)
	}
	slices.SortStableFunc(recs, func(x, y recording) int { return strings.Compare(x.ReceivedAt, y.ReceivedAt) })

	cleared := map[string]bool{}
	count := map[string]int{}
	plantedPrompt, plantedRead := false, false
	for _, r := range recs {
		ver := "unknown"
		if r.ClaudeVersion != nil && version.MatchString(*r.ClaudeVersion) {
			ver = *r.ClaudeVersion
		}
		// A string payload is garbage or truncated input: all of it is filler.
		r.Payload = a.value("", r.Payload)
		if p, ok := r.Payload.(map[string]any); ok {
			if !plantedPrompt && r.event == "UserPromptSubmit" {
				plantedPrompt = appendTo(p, "prompt")
			}
			if !plantedRead && r.event == "PostToolUse" && p["tool_name"] == "Read" {
				resp, _ := p["tool_response"].(map[string]any)
				file, _ := resp["file"].(map[string]any)
				plantedRead = appendTo(file, "content")
			}
		}

		if !cleared[ver] {
			if err := os.RemoveAll(filepath.Join(out, ver)); err != nil {
				return fmt.Errorf("clear old fixtures: %w", err)
			}
			cleared[ver] = true
		}
		dir := filepath.Join(out, ver, r.event)
		count[dir]++
		if err := writeJSON(filepath.Join(dir, fmt.Sprintf("%02d.json", count[dir])), r); err != nil {
			return err
		}
	}
	fmt.Printf("wrote %d hook fixtures to %s\n", len(recs), out)
	if !plantedPrompt || !plantedRead {
		return errors.New("no UserPromptSubmit or no Read response to plant the fake secrets in")
	}
	return nil
}

func appendTo(m map[string]any, key string) bool {
	s, ok := m[key].(string)
	if ok {
		m[key] = s + plantedSecrets
	}
	return ok
}

// otel writes the named protojson samples to <out>/otel/NN-<signal>.json.
func (a *anonymizer) otel(raw, out string, names []string) error {
	dir := filepath.Join(out, "otel")
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("clear old samples: %w", err)
	}
	for i, name := range names {
		var sample any
		if err := readJSON(filepath.Join(raw, "otel", filepath.Base(name)), &sample); err != nil {
			return err
		}
		signal := "logs"
		if strings.HasSuffix(name, "-metrics.json") {
			signal = "metrics"
		}
		path := filepath.Join(dir, fmt.Sprintf("%02d-%s.json", i+1, signal))
		if err := writeJSON(path, a.otlp(sample)); err != nil {
			return err
		}
	}
	fmt.Printf("wrote %d OTLP samples to %s\n", len(names), dir)
	return nil
}

// otlp anonymizes protojson. Free text only ever appears as a stringValue; the
// attribute key beside it decides what happens.
func (a *anonymizer) otlp(v any) any {
	switch x := v.(type) {
	case map[string]any:
		if key, ok := x["key"].(string); ok {
			if val, ok := x["value"].(map[string]any); ok {
				if s, ok := val["stringValue"].(string); ok {
					val["stringValue"] = a.attribute(key, s)
					return x
				}
			}
		}
		for k, child := range x {
			if s, ok := child.(string); ok && k == "stringValue" {
				// Log bodies are event names; anything else is filler.
				if !strings.HasPrefix(s, "claude_code.") {
					x[k] = filler(s)
				}
				continue
			}
			x[k] = a.otlp(child)
		}
		return x
	case []any:
		for i, child := range x {
			x[i] = a.otlp(child)
		}
		return x
	case string:
		return a.scrub(x)
	default:
		return v
	}
}

func (a *anonymizer) attribute(key, s string) string {
	if fake, ok := identity[key]; ok {
		return fake
	}
	if keptOTelKeys[key] || literal.MatchString(s) {
		return a.scrub(s)
	}
	return filler(s)
}

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("decode %s: %w", path, err)
	}
	return nil
}

func writeJSON(path string, v any) error {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("create dir: %w", err)
	}
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	return nil
}

func set(keys ...string) map[string]bool {
	m := make(map[string]bool, len(keys))
	for _, k := range keys {
		m[k] = true
	}
	return m
}

// recorded writes <out>/<version>/<event>/NN.json from one agent's `hook record`
// recordings in dir, replacing earlier fixtures of that version.
func (a *anonymizer) recorded(dir, out, ver string) error {
	if !version.MatchString(ver) {
		return fmt.Errorf("-version must be like 1.2.3, not %q", ver)
	}
	files, err := filepath.Glob(filepath.Join(dir, "*", "*.json"))
	if err != nil {
		return fmt.Errorf("list recordings: %w", err)
	}
	if len(files) == 0 {
		return fmt.Errorf("no recordings under %s", dir)
	}
	if err := os.RemoveAll(filepath.Join(out, ver)); err != nil {
		return fmt.Errorf("clear old fixtures: %w", err)
	}
	slices.Sort(files) // by event, then time
	count := map[string]int{}
	for _, f := range files {
		event := filepath.Base(filepath.Dir(f))
		var r struct {
			ReceivedAt string `json:"received_at"`
			Payload    any    `json:"payload"`
		}
		if !eventDir.MatchString(event) {
			continue
		}
		if err := readJSON(f, &r); err != nil {
			return err
		}
		if a.skipped(r.Payload) {
			continue
		}
		r.Payload = a.value("", r.Payload)
		// Fake secrets, for the redaction tests.
		if p, ok := r.Payload.(map[string]any); ok {
			switch event {
			case "UserPromptSubmit":
				appendTo(p, "prompt")
			case "PostToolUse":
				appendTo(p, "tool_response")
			}
		}
		count[event]++
		path := filepath.Join(out, ver, event, fmt.Sprintf("%02d.json", count[event]))
		if err := writeJSON(path, r); err != nil {
			return err
		}
	}
	fmt.Printf("wrote fixtures for %d events to %s\n", len(count), filepath.Join(out, ver))
	return nil
}
