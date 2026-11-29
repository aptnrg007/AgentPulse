// Package policy is what the user wants AgentPulse to say or do inside an
// agent. All of it is off by default. It is kept in policy.toml, which
// AgentPulse owns.
package policy

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/BurntSushi/toml"
)

// Mode is what happens to such a prompt.
type Mode string

// The modes. Skip, the default, does nothing: the finding is still recorded.
const (
	Skip  Mode = "skip"
	Warn  Mode = "warn"
	Block Mode = "block"
)

// Modes lists them.
var Modes = []Mode{Skip, Warn, Block}

// Policy is the contents of policy.toml.
type Policy struct {
	// Prompts is what happens to a submitted prompt that contains a secret.
	Prompts Mode `toml:"prompts"`
	// Notices tells the user, inside the agent, of high and critical findings.
	Notices bool `toml:"notices"`
}

// Path is the location of policy.toml under home.
func Path(home string) string { return filepath.Join(home, "policy.toml") }

// Load reads the policy. A missing file turns everything off. So does a file that
// cannot be read or understood, with an error: a mistake must not stop the
// user's prompts.
func Load(home string) (Policy, error) {
	off := Policy{Prompts: Skip}
	var p Policy
	meta, err := toml.DecodeFile(Path(home), &p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return off, nil
	case err != nil:
		return off, fmt.Errorf("load %s: %w", Path(home), err)
	case len(meta.Undecoded()) > 0:
		return off, fmt.Errorf("load %s: unknown key %s", Path(home), meta.Undecoded()[0])
	}
	if p.Prompts == "" {
		p.Prompts = Skip
	}
	if !slices.Contains(Modes, p.Prompts) {
		return off, fmt.Errorf("load %s: prompts is %q: it must be skip, warn or block", Path(home), p.Prompts)
	}
	return p, nil
}

// Save replaces policy.toml atomically.
func Save(home string, p Policy) error {
	if !slices.Contains(Modes, p.Prompts) {
		return fmt.Errorf("unknown mode %q: use skip, warn or block", p.Prompts)
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}
	tmp, err := os.CreateTemp(home, ".policy-*") // mode 0600
	if err != nil {
		return fmt.Errorf("write policy: %w", err)
	}
	defer os.Remove(tmp.Name()) // fails harmlessly once renamed
	_, werr := fmt.Fprintf(tmp, "# Written by `agentpulse policy set`.\nprompts = %q\nnotices = %t\n", p.Prompts, p.Notices)
	if err := errors.Join(werr, tmp.Sync(), tmp.Close()); err != nil {
		return fmt.Errorf("write policy: %w", err)
	}
	if err := os.Rename(tmp.Name(), Path(home)); err != nil {
		return fmt.Errorf("replace policy: %w", err)
	}
	return nil
}
