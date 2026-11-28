package claude

// The settings `env` entries that make Claude Code send usage to AgentPulse.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/aptnrg007/AgentPulse/internal/settings"
)

// envSuffix names the file listing the env keys install added.
const envSuffix = ".agentpulse-env"

type envVar struct{ key, value string }

// telemetryEnv sends only the log events, with the variables specific to logs,
// so that metrics and traces exported elsewhere are not redirected.
func telemetryEnv(endpoint string) []envVar {
	return []envVar{
		{"CLAUDE_CODE_ENABLE_TELEMETRY", "1"},
		{"OTEL_LOGS_EXPORTER", "otlp"},
		{"OTEL_EXPORTER_OTLP_LOGS_PROTOCOL", "http/protobuf"},
		{"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT", endpoint},
		{"OTEL_LOGS_EXPORT_INTERVAL", "2000"},
	}
}

// DefaultLogsEndpoint is where `agentpulse serve` receives telemetry.
const DefaultLogsEndpoint = "http://127.0.0.1:4318/v1/logs"

// installEnv adds the variables that are missing and returns their keys. It
// never changes a value the user set.
func installEnv(doc []byte, endpoint string) ([]byte, []string, error) {
	root, err := load(doc)
	if err != nil {
		return nil, nil, err
	}
	env := root.Child("env")
	if env != nil && env.Kind != '{' {
		return nil, nil, errors.New(`"env" is not an object`)
	}

	want := telemetryEnv(endpoint)
	var missing []envVar
	var conflicts []string
	for _, v := range want {
		switch current := env.Child(v.key); {
		case current == nil:
			missing = append(missing, v)
		case settings.StringAt(doc, current) != v.value:
			conflicts = append(conflicts, v.key)
		}
	}
	// Logs already exported, but not here: adding the endpoint would move them.
	if env.Child("OTEL_LOGS_EXPORTER") != nil && env.Child("OTEL_EXPORTER_OTLP_LOGS_ENDPOINT") == nil {
		conflicts = append(conflicts, "OTEL_LOGS_EXPORTER")
	}
	if len(conflicts) > 0 {
		return nil, nil, fmt.Errorf("telemetry is already configured differently (%s); "+
			"nothing was changed", strings.Join(conflicts, ", "))
	}
	if len(missing) == 0 {
		return doc, nil, nil
	}

	var added []string
	if env == nil {
		var all []string
		for _, v := range missing {
			all = append(all, fmt.Sprintf("%q:%q", v.key, v.value))
			added = append(added, v.key)
		}
		doc, err = settings.AppendMember(doc, root, root, "env", []byte("{"+strings.Join(all, ",")+"}"))
		return doc, added, err
	}
	for _, v := range missing {
		value, err := settings.Marshal(v.value)
		if err != nil {
			return nil, nil, err
		}
		if doc, err = settings.AppendMember(doc, root, root.Child("env"), v.key, value); err != nil {
			return nil, nil, err
		}
		if root, err = load(doc); err != nil {
			return nil, nil, err
		}
		added = append(added, v.key)
	}
	return doc, added, nil
}

// uninstallEnv removes the keys install added, unless the user has changed
// their values since, and "env" itself if that leaves it empty.
func uninstallEnv(doc []byte, keys []string, endpoint string) ([]byte, error) {
	ours := map[string]string{}
	for _, v := range telemetryEnv(endpoint) {
		ours[v.key] = v.value
	}
	// Last added, first removed: the inverse of installEnv.
	for i := len(keys) - 1; i >= 0; i-- {
		root, err := load(doc)
		if err != nil {
			return nil, err
		}
		env := root.Child("env")
		current := env.Child(keys[i])
		if current == nil || settings.StringAt(doc, current) != ours[keys[i]] {
			continue
		}
		if len(env.Members) == 1 {
			doc = settings.RemoveMember(doc, root, root.Get("env"))
		} else {
			doc = settings.RemoveMember(doc, env, env.Get(keys[i]))
		}
	}
	return doc, nil
}

// addedKeys reads the list of env keys install added to the file at target.
func addedKeys(target string) ([]string, error) {
	data, err := os.ReadFile(target + envSuffix)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read added env keys: %w", err)
	}
	var keys []string
	if err := json.Unmarshal(data, &keys); err != nil {
		return nil, fmt.Errorf("parse %s: %w", target+envSuffix, err)
	}
	return keys, nil
}
