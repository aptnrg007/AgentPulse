package privacy

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/aptnrg007/AgentPulse/internal/event"
)

// MaxCommandBytes is how much of a shell command is kept as the target.
const MaxCommandBytes = 512

// Policy says what may be persisted.
type Policy struct {
	Prompts, ToolInputs bool
	// ScanBytes bounds how much tool output and dropped content is scanned.
	ScanBytes int
}

// Apply makes e safe to write: it redacts everything that stays, drops content
// unless the policy captures it, scans tool output and then discards it, and
// records which rules matched.
func Apply(e *event.Envelope, p Policy) {
	counts := map[string]int{}
	redactions := 0
	count := func(hits []Hit) {
		for _, h := range hits {
			counts[h.Rule]++
		}
	}
	// keep redacts a string that will be persisted.
	keep := func(s string) string {
		hits := Scan(s)
		redactions += len(hits)
		return replace(s, hits)
	}

	// Short names, but from the payload like the rest.
	e.EventName = keep(e.EventName)
	if e.Model != nil {
		m := *e.Model
		m.Name = keep(m.Name)
		e.Model = &m
	}

	// The input holds everything the target was taken from, so hits are
	// counted from it and only from the target when there is no input.
	hasInput := e.Content != nil && len(e.Content.ToolInput) > 0
	if t := e.Tool; t != nil {
		if !hasInput {
			count(Scan(string(t.Target)))
		}
		target := keep(string(t.Target))
		if t.Category == event.Shell {
			// After redaction: cutting first could leave half a secret.
			target = truncate(target, MaxCommandBytes)
		}
		t.Target = event.NullString(target)
	}

	var kept event.Content
	if c := e.Content; c != nil {
		switch {
		case c.Prompt != "" && p.Prompts:
			// Redacted whole and then cut, so that no part of a secret is
			// left by the cut.
			hits := Scan(c.Prompt)
			count(hits)
			redactions += len(hits)
			kept.Prompt = replace(c.Prompt, hits)
			if len(kept.Prompt) > MaxPromptBytes {
				kept.Prompt = truncate(kept.Prompt, MaxPromptBytes) + truncatedMark
			}
		case c.Prompt != "":
			count(Scan(truncate(c.Prompt, p.ScanBytes)))
		}
		switch {
		case hasInput && p.ToolInputs:
			count(Scan(unescape(c.ToolInput, len(c.ToolInput))))
			input, n := RedactJSON(c.ToolInput)
			kept.ToolInput = input
			redactions += n
		case hasInput:
			count(Scan(unescape(c.ToolInput, p.ScanBytes)))
		}
	}
	e.Content = nil
	if kept.Prompt != "" || kept.ToolInput != nil {
		e.Content = &kept
	}

	count(Scan(unescape(e.Output, p.ScanBytes)))
	e.Output = nil

	hits := make([]event.DetectorHit, 0, len(counts))
	for rule, n := range counts {
		hits = append(hits, event.DetectorHit{Rule: rule, Count: n})
	}
	slices.SortFunc(hits, func(a, b event.DetectorHit) int { return strings.Compare(a.Rule, b.Rule) })
	e.Privacy = event.Privacy{ContentCaptured: e.Content != nil, Redactions: redactions, DetectorHits: hits}
}

// MaxPromptBytes is how much of a prompt is stored.
const MaxPromptBytes = 32 << 10

const truncatedMark = "…[TRUNCATED]"

// truncate cuts s to at most n bytes on a character boundary.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// unescape undoes the common JSON string escapes in the first limit bytes, so
// that text reads as it did before encoding. It also works on JSON that was cut
// short and on plain text.
func unescape(data []byte, limit int) string {
	if len(data) > limit {
		data = data[:limit]
	}
	return jsonEscapes.Replace(string(data))
}

var jsonEscapes = strings.NewReplacer(`\\`, `\`, `\"`, `"`, `\/`, `/`, `\n`, "\n", `\r`, "\r", `\t`, "\t")

// RedactJSON redacts every string in a JSON document, including a value that is
// only recognisable as secret from its key. Invalid JSON gives nil.
func RedactJSON(raw json.RawMessage) (json.RawMessage, int) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, 0
	}
	n := 0
	var walk func(key string, v any) any
	walk = func(key string, v any) any {
		switch x := v.(type) {
		case map[string]any:
			m := make(map[string]any, len(x))
			for k, child := range x {
				redacted, hits := Redact(k)
				n += hits
				m[redacted] = walk(k, child)
			}
			return m
		case []any:
			for i, child := range x {
				x[i] = walk(key, child)
			}
			return x
		case string:
			redacted, hits := Redact(x)
			if hits == 0 && key != "" {
				// Scan "key=value": a hit past the key is a secret value.
				prefix := key + "="
				if found := Scan(prefix + x); len(found) > 0 && found[0].Start >= len(prefix) {
					redacted = replace(prefix+x, found)[len(prefix):]
					hits = len(found)
				}
			}
			n += hits
			return redacted
		default:
			return v
		}
	}
	out, err := json.Marshal(walk("", value))
	if err != nil {
		return nil, 0
	}
	return out, n
}
