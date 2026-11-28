// Package security finds risky activity: dangerous commands, access to
// sensitive files and exposed secrets.
package security

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/aptnrg007/AgentPulse/internal/event"
)

//go:embed rules/*.toml
var builtin embed.FS

// OverrideDir, under the data directory, holds the user's rules.
const OverrideDir = "rules"

// Category is what a rule looks for.
type Category string

// The categories.
const (
	Secret           Category = "secret"
	DangerousCommand Category = "dangerous_command"
	SensitiveFile    Category = "sensitive_file"
)

// Severity ranks a finding.
type Severity string

// The severities, most severe first.
const (
	Critical Severity = "critical"
	High     Severity = "high"
	Medium   Severity = "medium"
	Low      Severity = "low"
	Info     Severity = "info"
)

// Severities lists them, most severe first.
var Severities = []Severity{Critical, High, Medium, Low, Info}

// Rule is one entry of a rule file. Exactly one of Command, Paths and Detector
// says what it matches.
type Rule struct {
	ID          string           `toml:"id"`
	Category    Category         `toml:"category"`
	Severity    Severity         `toml:"severity"`
	AppliesTo   []event.Category `toml:"applies_to"`
	Supersedes  []string         `toml:"supersedes"`
	Remediation string           `toml:"remediation"`

	Command *CommandMatch `toml:"command"`
	// Paths are globs for sensitive files, Except those that are not.
	Paths  []string `toml:"paths"`
	Except []string `toml:"except"`
	// Detector is the ID of a secret detector, or a glob over them.
	Detector string `toml:"detector"`
}

// CommandMatch describes one command. See rules/commands.toml.
type CommandMatch struct {
	Program    []string   `toml:"program"`
	Subcommand []string   `toml:"subcommand"`
	Flags      [][]string `toml:"flags"`
	ArgsAny    []string   `toml:"args_any"`
	Upstream   []string   `toml:"upstream"`
	Text       string     `toml:"text"`

	text *regexp.Regexp
}

// Engine holds the rules in force.
type Engine struct {
	rules []Rule // in file order
}

// Load reads the built-in rules and then the user's, which replace rules with
// the same ID and add the rest. If the user's cannot be used it returns the
// built-in rules and the error.
func Load(home string) (*Engine, error) {
	base, err := readRules(builtin, "rules")
	if err != nil {
		return nil, fmt.Errorf("built-in rules: %w", err)
	}
	engine := &Engine{rules: base}
	if home == "" {
		return engine, nil
	}
	dir := filepath.Join(home, OverrideDir)
	mine, err := readRules(os.DirFS(dir), ".")
	if err != nil {
		return engine, fmt.Errorf("%s: %w", dir, err)
	}
	merged := slices.Clone(base)
	for _, r := range mine {
		if i := slices.IndexFunc(merged, func(b Rule) bool { return b.ID == r.ID }); i >= 0 {
			merged[i] = r
		} else {
			merged = append(merged, r)
		}
	}
	return &Engine{rules: merged}, nil
}

func readRules(files fs.FS, dir string) ([]Rule, error) {
	entries, err := fs.ReadDir(files, dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var all []Rule
	for _, entry := range entries {
		if entry.IsDir() || path.Ext(entry.Name()) != ".toml" {
			continue
		}
		data, err := fs.ReadFile(files, path.Join(dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		var file struct {
			Rule []Rule `toml:"rule"`
		}
		meta, err := toml.Decode(string(data), &file)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", entry.Name(), err)
		}
		if unknown := meta.Undecoded(); len(unknown) > 0 {
			return nil, fmt.Errorf("%s: unknown key %s", entry.Name(), unknown[0])
		}
		for _, r := range file.Rule {
			if err := r.check(); err != nil {
				return nil, fmt.Errorf("%s: rule %q: %w", entry.Name(), r.ID, err)
			}
			all = append(all, r)
		}
	}
	return all, nil
}

// check validates a rule and compiles its expression.
func (r *Rule) check() error {
	switch {
	case r.ID == "" || strings.ContainsAny(r.ID, " |"):
		return errors.New("id is missing or has spaces or |")
	case !slices.Contains([]Category{Secret, DangerousCommand, SensitiveFile}, r.Category):
		return fmt.Errorf("unknown category %q", r.Category)
	case !slices.Contains(Severities, r.Severity):
		return fmt.Errorf("unknown severity %q", r.Severity)
	case len(r.AppliesTo) == 0:
		return errors.New("applies_to is empty")
	}
	for _, c := range r.AppliesTo {
		if !slices.Contains(event.Categories, c) {
			return fmt.Errorf("unknown tool category %q", c)
		}
	}
	kinds := 0
	for _, given := range []bool{r.Command != nil, len(r.Paths) > 0, r.Detector != ""} {
		if given {
			kinds++
		}
	}
	if kinds != 1 {
		return errors.New("needs exactly one of command, paths and detector")
	}
	patterns := slices.Concat(r.Paths, r.Except, []string{r.Detector})
	if c := r.Command; c != nil {
		if len(c.Program) == 0 {
			return errors.New("command.program is empty")
		}
		patterns = append(patterns, c.ArgsAny...)
		if c.Text != "" {
			re, err := regexp.Compile(c.Text)
			if err != nil {
				return fmt.Errorf("command.text: %w", err)
			}
			c.text = re
		}
	}
	for _, p := range patterns {
		if _, err := path.Match(p, ""); err != nil {
			return fmt.Errorf("bad pattern %q: %w", p, err)
		}
	}
	return nil
}

// matchAny reports whether v matches one of the glob patterns.
func matchAny(patterns []string, v string) bool {
	return slices.ContainsFunc(patterns, func(p string) bool {
		ok, err := path.Match(p, v)
		return err == nil && ok
	})
}

// Remediation is the advice of a rule, or empty if there is no such rule.
func (e *Engine) Remediation(id string) string {
	for _, r := range e.rules {
		if r.ID == id {
			return r.Remediation
		}
	}
	return ""
}
