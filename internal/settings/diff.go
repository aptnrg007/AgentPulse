package settings

import (
	"fmt"
	"strings"
)

const diffContext = 3

// UnifiedDiff describes how the lines of before become those of after. It is
// meant for settings files, which are small.
func UnifiedDiff(name string, before, after []byte) string {
	a, b := splitLines(string(before)), splitLines(string(after))
	// longest[i][j] is the length of the common subsequence of a[i:] and b[j:].
	longest := make([][]int, len(a)+1)
	for i := range longest {
		longest[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				longest[i][j] = longest[i+1][j+1] + 1
			} else {
				longest[i][j] = max(longest[i+1][j], longest[i][j+1])
			}
		}
	}

	type line struct {
		op   byte
		text string
		i, j int // lines of a and b before this one
	}
	var lines []line
	for i, j := 0, 0; i < len(a) || j < len(b); {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			lines = append(lines, line{' ', a[i], i, j})
			i, j = i+1, j+1
		case i < len(a) && (j == len(b) || longest[i+1][j] >= longest[i][j+1]):
			lines = append(lines, line{'-', a[i], i, j})
			i++
		default:
			lines = append(lines, line{'+', b[j], i, j})
			j++
		}
	}

	var out strings.Builder
	for from := 0; from < len(lines); {
		if lines[from].op == ' ' {
			from++
			continue
		}
		// A hunk runs on while the next change is within twice the context.
		to := from + 1
		for next := to; next < len(lines) && next-to <= 2*diffContext; next++ {
			if lines[next].op != ' ' {
				to = next + 1
			}
		}
		start, end := max(0, from-diffContext), min(len(lines), to+diffContext)
		removed, added := 0, 0
		for _, l := range lines[start:end] {
			if l.op != '+' {
				removed++
			}
			if l.op != '-' {
				added++
			}
		}
		// An empty side is numbered by the line before it.
		oldStart, newStart := lines[start].i+1, lines[start].j+1
		if removed == 0 {
			oldStart--
		}
		if added == 0 {
			newStart--
		}
		if out.Len() == 0 {
			fmt.Fprintf(&out, "--- %s\n+++ %s\n", name, name)
		}
		fmt.Fprintf(&out, "@@ -%d,%d +%d,%d @@\n", oldStart, removed, newStart, added)
		for _, l := range lines[start:end] {
			out.WriteByte(l.op)
			out.WriteString(l.text)
			if !strings.HasSuffix(l.text, "\n") {
				out.WriteString("\n\\ No newline at end of file\n")
			}
		}
		from = end
	}
	return out.String()
}

// splitLines keeps each line's newline.
func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.SplitAfter(s, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}
