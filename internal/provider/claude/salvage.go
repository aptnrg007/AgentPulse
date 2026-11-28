package claude

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
)

var (
	tailToolUseID = regexp.MustCompile(`"tool_use_id":\s*"([A-Za-z0-9_-]{1,128})"`)
	tailDuration  = regexp.MustCompile(`"duration_ms":\s*(\d{1,12})`)
)

// Salvage rebuilds a payload that was too large to keep whole, from its first
// bytes and its last. It keeps the fields that were complete in head, and takes
// tool_use_id and duration_ms from tail: Claude Code writes them after the
// large tool_response.
func Salvage(head, tail []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(head))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New("truncated payload is not an object")
	}
	fields := map[string]json.RawMessage{}
	for dec.More() {
		key, err := dec.Token()
		name, ok := key.(string)
		if err != nil || !ok {
			break
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			break
		}
		fields[name] = value
	}

	// The last match: an earlier one would be inside the large field.
	last := func(key string, pattern *regexp.Regexp, quote bool) {
		m := pattern.FindAllSubmatch(tail, -1)
		if _, have := fields[key]; have || m == nil {
			return
		}
		value := string(m[len(m)-1][1])
		if quote {
			value = `"` + value + `"`
		}
		fields[key] = json.RawMessage(value)
	}
	last("tool_use_id", tailToolUseID, true)
	last("duration_ms", tailDuration, false)
	return json.Marshal(fields)
}
