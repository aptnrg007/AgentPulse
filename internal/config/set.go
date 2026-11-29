package config

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/aptnrg007/AgentPulse/internal/settings"
)

var (
	tableLine = regexp.MustCompile(`^\s*(\[\[?)\s*([^\[\]]*?)\s*\]\]?\s*(?:#.*)?\r?$`)
	// The key as written inside [capture], or dotted before any table.
	inCapture = regexp.MustCompile(`^(\s*prompts\s*=\s*)(?:true|false)(\s*(?:#.*)?\r?)$`)
	dotted    = regexp.MustCompile(`^(\s*capture\s*\.\s*prompts\s*=\s*)(?:true|false)(\s*(?:#.*)?\r?)$`)
	anyDotted = regexp.MustCompile(`^\s*capture\s*\.`)
)

// SetCapturePrompts changes capture.prompts in config.toml, keeping everything
// else in the file as it is. The file is backed up and replaced atomically. It
// refuses, changing nothing, when it cannot make exactly that change.
func SetCapturePrompts(home string, on bool) error {
	before, err := Load(home)
	if err != nil {
		return fmt.Errorf("correct config.toml first: %w", err)
	}
	change, _, err := settings.Read(Path(home))
	if err != nil {
		return err
	}
	change.After = withPrompts(change.Before, on)

	// Whatever shape the file has, only this setting may differ.
	want := before
	want.Capture.Prompts = on
	got, err := parse(string(change.After))
	if err != nil || got != want {
		return fmt.Errorf("%s is laid out in a way that cannot be edited safely: set capture.prompts = %t in it by hand",
			Path(home), on)
	}
	if _, err := change.Apply(); err != nil {
		return errors.Join(errors.New("config.toml was not changed"), err)
	}
	return nil
}

// withPrompts returns doc with capture.prompts set.
func withPrompts(doc []byte, on bool) []byte {
	value := strconv.FormatBool(on)
	end := "\n"
	if bytes.Contains(doc, []byte("\r\n")) {
		end = "\r\n"
	}
	lines := strings.SplitAfter(string(doc), "\n")

	table, header, dottedAt := "", -1, -1
	for i, line := range lines {
		text := strings.TrimSuffix(line, "\n")
		if m := tableLine.FindStringSubmatch(text); m != nil {
			table = m[2]
			if m[1] == "[" && table == "capture" {
				header = i
			}
			continue
		}
		var key *regexp.Regexp
		switch table {
		case "capture":
			key = inCapture
		case "":
			key = dotted
			if anyDotted.MatchString(text) {
				dottedAt = i
			}
		default:
			continue
		}
		if m := key.FindStringSubmatch(text); m != nil {
			lines[i] = m[1] + value + m[2] + line[len(text):]
			return []byte(strings.Join(lines, ""))
		}
	}

	// Not set yet: add it where [capture] is, or at the end.
	insert := func(after int, text string) []byte {
		if !strings.HasSuffix(lines[after], "\n") {
			lines[after] += end
		}
		return []byte(strings.Join(slices.Insert(lines, after+1, text+end), ""))
	}
	switch {
	case header >= 0:
		return insert(header, "prompts = "+value)
	case dottedAt >= 0:
		return insert(dottedAt, "capture.prompts = "+value)
	}
	text := string(doc)
	if text != "" {
		if !strings.HasSuffix(text, "\n") {
			text += end
		}
		text += end
	}
	return []byte(text + "[capture]" + end + "prompts = " + value + end)
}
