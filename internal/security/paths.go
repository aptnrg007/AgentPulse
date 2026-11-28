package security

import (
	"path"
	"slices"
	"strings"
)

// expandHome turns ~ and $HOME at the start of a path into the home directory.
func expandHome(p, home string) string {
	if home == "" {
		return p
	}
	for _, prefix := range []string{"~", "$HOME"} {
		if p == prefix {
			return home
		}
		if rest, ok := strings.CutPrefix(p, prefix+"/"); ok {
			return path.Join(home, rest)
		}
	}
	return p
}

// matchPath reports whether file, already absolute where it can be, matches one
// of the patterns.
func matchPath(patterns []string, file, home string) bool {
	name := path.Base(file)
	return slices.ContainsFunc(patterns, func(pattern string) bool {
		if !strings.Contains(pattern, "/") {
			ok, err := path.Match(pattern, name)
			return err == nil && ok
		}
		pattern = expandHome(pattern, home)
		if dir, ok := strings.CutSuffix(pattern, "/*"); ok {
			return strings.HasPrefix(file, dir+"/")
		}
		ok, err := path.Match(pattern, file)
		return err == nil && ok
	})
}

// sensitive returns the rules a file matches, for a tool of the given category.
func (e *Engine) sensitive(file, cwd, home string, applies func(*Rule) bool) []*Rule {
	if file == "" {
		return nil
	}
	file = expandHome(file, home)
	if !path.IsAbs(file) && cwd != "" {
		file = path.Join(cwd, file)
	}
	file = path.Clean(file)
	var out []*Rule
	for i := range e.rules {
		r := &e.rules[i]
		if len(r.Paths) > 0 && applies(r) && matchPath(r.Paths, file, home) && !matchPath(r.Except, file, home) {
			out = append(out, r)
		}
	}
	return out
}

// Sensitive reports whether a file, relative to dir if not absolute, matches a
// sensitive file rule.
func (e *Engine) Sensitive(file, dir, userDir string) bool {
	return len(e.sensitive(file, dir, userDir, func(*Rule) bool { return true })) > 0
}

// mentions are commands whose arguments are text rather than files.
var mentions = []string{"echo", "printf"}

// patternFirst are commands whose first argument is a pattern, not a file.
var patternFirst = []string{"grep", "egrep", "fgrep", "rg", "ag", "sed", "awk"}

// files lists the words of a command that name files it reads or writes.
func files(c command) []string {
	out := slices.Clone(c.redirects)
	if slices.Contains(mentions, c.name) {
		return out
	}
	positional := 0
	for i := 0; i < len(c.args); i++ {
		a := c.args[i]
		switch {
		case a == "-name" || a == "-iname" || a == "-path" || a == "-e":
			i++ // a pattern follows
		case strings.HasPrefix(a, "--exclude") || strings.HasPrefix(a, "--include") || strings.HasPrefix(a, "--glob"):
		case strings.HasPrefix(a, "-"):
			if _, value, ok := strings.Cut(a, "="); ok {
				out = append(out, value)
			}
		default:
			positional++
			if positional == 1 && slices.Contains(patternFirst, c.name) {
				continue
			}
			// "@file" is how curl reads a file into a request.
			out = append(out, strings.TrimPrefix(a, "@"))
		}
	}
	return out
}
