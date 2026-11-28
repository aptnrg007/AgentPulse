package security

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/aptnrg007/AgentPulse/internal/event"
	"github.com/aptnrg007/AgentPulse/internal/privacy"
)

const (
	keyFile     = "key"
	maxEvidence = 200
	// maxContent and maxLines bound how much written text is checked.
	maxContent = 256 << 10
	maxLines   = 2000
)

// The sources of a finding.
const (
	sourceCommand = "command"
	sourceContent = "content"
	sourcePath    = "path"
	sourceSecret  = "secret"
)

// Key returns the per-install key that fingerprints findings, creating it on
// first use.
func Key(home string) ([]byte, error) {
	file := filepath.Join(home, keyFile)
	key, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		if err := createKey(home, file); err != nil {
			return nil, err
		}
		key, err = os.ReadFile(file)
	}
	if err != nil {
		return nil, fmt.Errorf("read key: %w", err)
	}
	if len(key) < 32 {
		return nil, fmt.Errorf("%s is too short; delete it to make a new one", file)
	}
	return key, nil
}

// createKey writes a new key unless another process gets there first.
func createKey(home, file string) error {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return fmt.Errorf("generate key: %w", err)
	}
	tmp, err := os.CreateTemp(home, ".key-*") // mode 0600
	if err != nil {
		return fmt.Errorf("create key: %w", err)
	}
	defer os.Remove(tmp.Name())
	_, werr := tmp.Write(key)
	if err := errors.Join(werr, tmp.Close()); err != nil {
		return fmt.Errorf("write key: %w", err)
	}
	// A link never replaces an existing key, and appears complete.
	if err := os.Link(tmp.Name(), file); err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("save key: %w", err)
	}
	return nil
}

// Input is what an event's tool was given. Capture it before redaction.
type Input struct {
	// Target is the whole command of a shell tool, or the path of a file tool.
	Target string
	// Written is the text a file tool writes.
	Written []string
}

// Capture takes from an event what the rules look at.
func Capture(e event.Envelope) Input {
	var in Input
	if e.Tool == nil {
		return in
	}
	in.Target = string(e.Tool.Target)
	if e.Tool.Category != event.FileWrite || e.Content == nil {
		return in
	}
	var input struct {
		Content   string `json:"content"`
		NewString string `json:"new_string"`
		NewSource string `json:"new_source"`
		Edits     []struct {
			NewString string `json:"new_string"`
		} `json:"edits"`
	}
	// A field of the wrong type only loses that field.
	_ = json.Unmarshal(e.Content.ToolInput, &input)
	texts := []string{input.Content, input.NewString, input.NewSource}
	for _, edit := range input.Edits {
		texts = append(texts, edit.NewString)
	}
	in.Written = slices.DeleteFunc(texts, func(s string) bool { return s == "" })
	return in
}

// Context is what findings depend on beyond the event.
type Context struct {
	Key     []byte
	UserDir string // the user's home directory
}

// Findings applies the rules to an event that has been through the privacy
// policy, with the input captured before it. Given a stored event and
// Capture(stored), it arrives at the same fingerprints.
//
// Only a shell tool's command counts as running something. The same text in a
// written file is at most informational.
func (e *Engine) Findings(ev event.Envelope, in Input, c Context) []event.Finding {
	switch ev.Kind {
	// Not permission requests: they repeat a tool call without its ID.
	case event.ToolStarted, event.ToolCompleted, event.ToolFailed, event.PromptSubmitted:
	default:
		return nil
	}
	f := &finder{engine: e, event: ev, context: c, seen: map[string]bool{}}
	if t := ev.Tool; t != nil {
		cwd, _ := ev.ProviderData["cwd"].(string)
		switch t.Category {
		case event.Shell:
			f.command(in.Target, cwd)
		case event.FileRead, event.FileWrite:
			for _, r := range e.sensitive(in.Target, cwd, c.UserDir, f.applies) {
				f.add(r, r.Severity, sourcePath, "", t.Name+" "+relative(in.Target, cwd))
			}
			f.written(in.Written)
		}
	}
	f.secrets()
	return f.out
}

type finder struct {
	engine  *Engine
	event   event.Envelope
	context Context
	seen    map[string]bool
	out     []event.Finding
}

func (f *finder) applies(r *Rule) bool {
	return f.event.Tool != nil && slices.Contains(r.AppliesTo, f.event.Tool.Category)
}

// add records a finding once per rule, source and tool call: a call's start and
// end give the same fingerprint.
func (f *finder) add(r *Rule, severity Severity, source, subject, evidence string) {
	call := string(f.event.Correlation.ToolUseID)
	if call == "" {
		call = f.event.ID
	}
	mac := hmac.New(sha256.New, f.context.Key)
	// The subject keeps apart what one rule finds twice in a call, such as two
	// detectors of a secret.
	fmt.Fprintf(mac, "%s|%s|%s|%s|%s", r.ID, f.event.SessionID, call, source, subject)
	fingerprint := hex.EncodeToString(mac.Sum(nil))
	if f.seen[fingerprint] {
		return
	}
	f.seen[fingerprint] = true
	f.out = append(f.out, event.Finding{
		Fingerprint: fingerprint, Rule: r.ID, Category: string(r.Category), Severity: string(severity),
		Source: source, Evidence: clean(evidence),
	})
}

// relative drops the working directory from a path inside it, so that evidence
// shows the part that matters.
func relative(target, cwd string) string {
	if rest, ok := strings.CutPrefix(target, cwd+"/"); ok && cwd != "" {
		return rest
	}
	return target
}

// clean redacts evidence and then shortens it: in that order, so that no part
// of a secret is left by the cut.
func clean(s string) string {
	s, _ = privacy.Redact(s)
	if len(s) <= maxEvidence {
		return s
	}
	n := maxEvidence
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

func (f *finder) command(script, cwd string) {
	for _, hit := range f.engine.MatchScript(script) {
		if f.applies(hit.Rule) {
			f.add(hit.Rule, hit.Rule.Severity, sourceCommand, "", hit.Command)
		}
	}
	for _, c := range parseScript(script) {
		for _, file := range files(c) {
			for _, r := range f.engine.sensitive(file, cwd, f.context.UserDir, f.applies) {
				f.add(r, r.Severity, sourcePath, "", c.source)
			}
		}
	}
}

// written looks for commands in text being written to a file, a line at a time.
func (f *finder) written(texts []string) {
	lines := 0
	size := 0
	for _, text := range texts {
		for line := range strings.SplitSeq(text, "\n") {
			lines++
			size += len(line)
			if lines > maxLines || size > maxContent {
				return
			}
			line = strings.TrimSpace(line)
			for _, prefix := range []string{"$ ", "> ", "- ", "RUN ", "run: "} {
				line = strings.TrimPrefix(line, prefix)
			}
			for _, hit := range f.engine.MatchScript(line) {
				f.add(hit.Rule, Info, sourceContent, "", path.Base(string(f.event.Tool.Target))+": "+hit.Command)
			}
		}
	}
}

// secrets turns the privacy policy's detector hits into findings.
func (f *finder) secrets() {
	where := "prompt"
	informational := false
	if t := f.event.Tool; t != nil {
		cwd, _ := f.event.ProviderData["cwd"].(string)
		where = t.Name + " " + relative(string(t.Target), cwd)
		// Writing a file that holds the shape of a secret, such as a test
		// fixture, is not using one.
		informational = t.Category == event.FileWrite
	}
	for _, hit := range f.event.Privacy.DetectorHits {
		r := f.engine.secretRule(hit.Rule)
		if r == nil || f.event.Tool != nil && !f.applies(r) {
			continue
		}
		severity := r.Severity
		if informational {
			severity = Info
		}
		f.add(r, severity, sourceSecret, hit.Rule, hit.Rule+" in "+where)
	}
}

// secretRule is the rule for a detector: one naming it exactly, else the
// longest pattern that matches.
func (e *Engine) secretRule(detector string) *Rule {
	var best *Rule
	for i := range e.rules {
		r := &e.rules[i]
		if r.Detector == detector {
			return r
		}
		if r.Detector != "" && matchAny([]string{r.Detector}, detector) && (best == nil || len(r.Detector) > len(best.Detector)) {
			best = r
		}
	}
	return best
}
