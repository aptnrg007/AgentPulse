package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// problems says what in a hook log is more than a few slow runs. A shared
// machine can stall one run past its deadline: the hook then spools the event,
// or leaves upkeep for later, as it should. Anything else, or more than allowed
// of those, is a fault.
func problems(log string, allowed int) []string {
	var out []string
	slow := 0
	for line := range strings.Lines(log) {
		var entry struct {
			Level string `json:"level"`
			Msg   string `json:"msg"`
			Error string `json:"error"`
		}
		switch err := json.Unmarshal([]byte(line), &entry); {
		case err == nil && entry.Level == "WARN" && entry.Error == "context deadline exceeded" &&
			(entry.Msg == "event spooled" || entry.Msg == "event stored; upkeep did not finish"):
			slow++
		default:
			out = append(out, strings.TrimSpace(line))
		}
	}
	if slow > allowed {
		out = append(out, fmt.Sprintf("%d runs missed the deadline, more than %d", slow, allowed))
	}
	return out
}

func TestProblems(t *testing.T) {
	line := func(level, msg, why string) string {
		return `{"level":"` + level + `","msg":"` + msg + `","error":"` + why + `"}` + "\n"
	}
	spooled := line("WARN", "event spooled", "context deadline exceeded")
	upkeep := line("WARN", "event stored; upkeep did not finish", "context deadline exceeded")
	for _, tt := range []struct {
		name, log string
		want      int
	}{
		{"nothing", "", 0},
		{"a few slow runs", spooled + upkeep, 0},
		{"too many", spooled + spooled + spooled, 1},
		{"lost", line("ERROR", "event lost", "context deadline exceeded"), 1},
		{"spooled for another reason", line("WARN", "event spooled", "database is locked"), 1},
		{"another warning", line("WARN", "security rules", "context deadline exceeded"), 1},
		{"not JSON", "panic: oh\n", 1},
	} {
		if got := problems(tt.log, 2); len(got) != tt.want {
			t.Errorf("%s: %q", tt.name, got)
		}
	}
}
