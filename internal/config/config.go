// Package config resolves the AgentPulse data directory and loads config.toml.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Config is the effective configuration: defaults overlaid with config.toml.
type Config struct {
	Capture   Capture   `toml:"capture"`
	Hook      Hook      `toml:"hook"`
	Sessions  Sessions  `toml:"sessions"`
	Retention Retention `toml:"retention"`
	Log       Log       `toml:"log"`
}

// Capture says what content is persisted, always redacted. Prompts are by
// default; tool inputs are not.
type Capture struct {
	Prompts    bool `toml:"prompts"`
	ToolInputs bool `toml:"tool_inputs"`
}

// Hook bounds the hook hot path.
type Hook struct {
	DeadlineMS        int `toml:"deadline_ms"`
	MaxStdinBytes     int `toml:"max_stdin_bytes"`
	ScanResponseBytes int `toml:"scan_response_bytes"`
}

// Sessions controls how sessions are reported.
type Sessions struct {
	IdleTimeout Duration `toml:"idle_timeout"`
}

// Retention says how long recorded data is kept.
type Retention struct {
	// Days is how long after its last event a session is deleted. 0 keeps
	// everything.
	Days int `toml:"days"`
}

// Log controls the log files.
type Log struct {
	Level string `toml:"level"`
}

// Duration is a time.Duration written as a string such as "2h".
type Duration time.Duration

// UnmarshalText parses a Go duration string.
func (d *Duration) UnmarshalText(text []byte) error {
	v, err := time.ParseDuration(string(text))
	if err != nil {
		return fmt.Errorf("parse duration: %w", err)
	}
	*d = Duration(v)
	return nil
}

// MarshalText formats the duration so that UnmarshalText reads it back.
func (d Duration) MarshalText() ([]byte, error) {
	return []byte(time.Duration(d).String()), nil
}

// maxRetentionDays keeps the cutoff within what a time can hold.
const maxRetentionDays = 36500

var logLevels = []string{"debug", "info", "warn", "error"}

// Default returns the configuration used when config.toml says nothing.
func Default() Config {
	return Config{
		Capture: Capture{Prompts: true},
		Hook: Hook{
			DeadlineMS:        250,
			MaxStdinBytes:     4 << 20,
			ScanResponseBytes: 256 << 10,
		},
		Sessions:  Sessions{IdleTimeout: Duration(2 * time.Hour)},
		Retention: Retention{Days: 90},
		Log:       Log{Level: "info"},
	}
}

// Home returns the data directory: $AGENTPULSE_HOME, or ~/.agentpulse.
func Home() (string, error) {
	if dir := os.Getenv("AGENTPULSE_HOME"); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find home dir: %w", err)
	}
	return filepath.Join(home, ".agentpulse"), nil
}

// Path returns the location of config.toml under home.
func Path(home string) string {
	return filepath.Join(home, "config.toml")
}

// fallback is used when config.toml cannot be read. It captures no content: a
// mistake elsewhere in the file must not undo an opt-out.
func fallback() Config {
	cfg := Default()
	cfg.Capture = Capture{}
	return cfg
}

// Load reads config.toml under home. A missing file gives the defaults. On any
// error it returns the defaults without content capture, so that a caller that
// must not fail, such as the hook, can carry on.
func Load(home string) (Config, error) {
	path := Path(home)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return fallback(), fmt.Errorf("load %s: %w", path, err)
	}
	cfg, err := parse(string(data))
	if err != nil {
		return fallback(), fmt.Errorf("load %s: %w", path, err)
	}
	return cfg, nil
}

// parse overlays a config file on the defaults and checks it.
func parse(data string) (Config, error) {
	cfg := Default()
	meta, err := toml.Decode(data, &cfg)
	if err != nil {
		return cfg, err
	}
	if unknown := meta.Undecoded(); len(unknown) > 0 {
		keys := make([]string, len(unknown))
		for i, k := range unknown {
			keys[i] = k.String()
			if near := closest(k.String()); near != "" {
				keys[i] += " (did you mean " + near + "?)"
			}
		}
		return cfg, fmt.Errorf("unknown keys: %s", strings.Join(keys, ", "))
	}
	return cfg, cfg.validate()
}

func (c Config) validate() error {
	var errs []error
	bad := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	if c.Hook.DeadlineMS <= 0 {
		bad("hook.deadline_ms is %d: it must be positive, in milliseconds, such as 250", c.Hook.DeadlineMS)
	}
	if c.Hook.MaxStdinBytes <= 0 {
		bad("hook.max_stdin_bytes is %d: it must be positive, such as %d", c.Hook.MaxStdinBytes, 4<<20)
	}
	if c.Sessions.IdleTimeout <= 0 {
		bad("sessions.idle_timeout is %s: it must be positive, such as \"2h\"", time.Duration(c.Sessions.IdleTimeout))
	}
	if c.Retention.Days < 0 || c.Retention.Days > maxRetentionDays {
		bad("retention.days is %d: it must be 0 to %d, where 0 keeps everything", c.Retention.Days, maxRetentionDays)
	}
	if c.Hook.ScanResponseBytes < 0 {
		bad("hook.scan_response_bytes is %d: it must not be negative", c.Hook.ScanResponseBytes)
	}
	if !slices.Contains(logLevels, c.Log.Level) {
		bad("log.level is %q: it must be one of %s", c.Log.Level, strings.Join(logLevels, ", "))
	}
	return errors.Join(errs...)
}

// knownKeys lists every key that config.toml can have.
func knownKeys() []string {
	var keys []string
	t := reflect.TypeFor[Config]()
	for i := range t.NumField() {
		section := t.Field(i)
		for j := range section.Type.NumField() {
			keys = append(keys, section.Tag.Get("toml")+"."+section.Type.Field(j).Tag.Get("toml"))
		}
	}
	return keys
}

// closest is the known key a mistyped one probably meant, or empty.
func closest(key string) string {
	best, distance := "", 4 // further than three edits is a different word
	for _, k := range knownKeys() {
		// Also compare without the section, for a key put in the wrong one.
		_, name, _ := strings.Cut(k, ".")
		d := edits(key, k)
		if _, short, ok := strings.Cut(key, "."); ok {
			d = min(d, edits(short, name)+1)
		} else {
			d = min(d, edits(key, name)+1)
		}
		if d < distance {
			best, distance = k, d
		}
	}
	return best
}

// edits is the Levenshtein distance between two strings.
func edits(a, b string) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := range len(a) {
		diagonal := row[0]
		row[0] = i + 1
		for j := range len(b) {
			cost := diagonal
			if a[i] != b[j] {
				cost++
			}
			diagonal = row[j+1]
			row[j+1] = min(cost, row[j]+1, row[j+1]+1)
		}
	}
	return row[len(b)]
}
