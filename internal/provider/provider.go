// Package provider is what AgentPulse needs from each coding agent it observes.
// Everything specific to an agent lives in a subpackage; the hook pipeline,
// storage, analytics and security rules are shared.
package provider

import (
	"context"
	"encoding/json"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/event"
	"github.com/aptnrg007/AgentPulse/internal/settings"
)

// Provider adapts one coding agent.
type Provider interface {
	// ID is the name stored with its events, such as "claude_code".
	ID() string
	// Command is its name on the command line, as in `hook <command>`.
	Command() string
	// Name is what people call it.
	Name() string
	// Present reports whether the agent appears to be on this machine.
	Present() bool
	// AgentVersion asks the installed agent for its version, or is "". It may
	// take a while: never call it from a hook.
	AgentVersion(ctx context.Context) string

	// Capabilities declares what this version of the agent reports, in the
	// order of CapabilityNames. An empty version means the newest tested one.
	Capabilities(version string) []Capability

	// Normalize turns a hook payload into an envelope that has not been
	// through the privacy policy. It does no I/O.
	Normalize(payload []byte, receivedAt time.Time) (event.Envelope, error)
	// Foreign reports that a payload is from another agent that runs this one's
	// hooks. Nothing of it is recorded.
	Foreign(payload []byte, getenv func(string) string) bool
	// Salvage rebuilds a payload too large to keep, from its ends.
	Salvage(head, tail []byte) ([]byte, error)
	// FileInput reads from a file tool's input any paths besides the event's
	// target, and the text being written, for the security rules.
	FileInput(toolName string, input json.RawMessage) (paths, written []string)
	// Version is the agent's version, if its hook environment says.
	Version(getenv func(string) string) string

	// Events are the hook events AgentPulse registers.
	Events() []string
	// SettingsFile is the file install edits: the user's, or the project's.
	SettingsFile(project bool) (string, error)
	// SettingsFiles are all the files the agent reads hooks from here.
	SettingsFiles() ([]string, error)
	PlanInstall(path string, opts InstallOptions) (settings.Change, error)
	PlanUninstall(path string) (settings.Change, error)
	// Registered returns, per event, the binaries AgentPulse's handlers in the
	// file run. A missing file has none.
	Registered(path string) (map[string][]string, error)
	// Diagnose checks what only this agent's settings can get wrong.
	Diagnose(ctx context.Context) []Check
	// CheckVersion compares the installed agent with what has been tested.
	CheckVersion(ctx context.Context) Check
}

// InstallOptions is what to register.
type InstallOptions struct {
	Binary string
	// Project says the project's settings are being edited.
	Project bool
	// Usage also sets up the export of token usage, for a UsageSetup.
	Usage bool
}

// UsageSetup is a Provider whose token usage needs to be switched on.
type UsageSetup interface {
	// UsageNote is what the user must know after install did so.
	UsageNote() string
}

// PromptEnforcer is a Provider that can warn about or reject a submitted
// prompt through its hook's output.
type PromptEnforcer interface {
	// PromptReply is what to print. message must quote nothing from the prompt.
	PromptReply(block bool, message string) []byte
}

// Notifier is a Provider that can show the user a message from a hook without
// deciding anything.
type Notifier interface {
	// Notice is what to print for the agent's event of that name, or nil if the
	// message would not be shown there.
	Notice(eventName, message string) []byte
}

// PostInstall is a Provider whose hooks need something more from the user.
type PostInstall interface {
	AfterInstall() string
}

// Level is how a check turned out.
type Level int

const (
	Pass Level = iota
	Warn
	Fail
)

// Check is one line of `agentpulse doctor`.
type Check struct {
	Level  Level
	Text   string
	Remedy string
}
