package security

import (
	"slices"
	"strings"
)

// globalValueFlags are the flags that may precede a subcommand and take a value.
var globalValueFlags = map[string][]string{
	"git":     {"-C", "-c", "--git-dir", "--work-tree", "--namespace"},
	"kubectl": {"-n", "--namespace", "--context", "--kubeconfig", "--cluster", "--user", "-s", "--server"},
}

// split separates a command's flags from its other arguments. A cluster such as
// -rf also counts as -r and -f.
func split(c command) (flags map[string]bool, positional []string) {
	flags = map[string]bool{}
	valueFlags := globalValueFlags[c.name]
	for i := 0; i < len(c.args); i++ {
		a := c.args[i]
		switch {
		case a == "--":
			return flags, append(positional, c.args[i+1:]...)
		case len(positional) == 0 && slices.Contains(valueFlags, a):
			i++
		case strings.HasPrefix(a, "--"):
			name, _, _ := strings.Cut(a, "=")
			flags[name] = true
		case len(a) > 1 && a[0] == '-':
			flags[a] = true // single-dash long flags, as in terraform
			for _, r := range a[1:] {
				flags["-"+string(r)] = true
			}
		default:
			positional = append(positional, a)
		}
	}
	return flags, positional
}

// normalizePath drops redundant slashes, so that //, ~/ and $HOME/ read as /,
// ~ and $HOME.
func normalizePath(a string) string {
	for strings.Contains(a, "//") {
		a = strings.ReplaceAll(a, "//", "/")
	}
	if len(a) > 1 {
		a = strings.TrimSuffix(a, "/")
	}
	return a
}

func (m *CommandMatch) matches(c command) bool {
	if !slices.Contains(m.Program, c.name) {
		return false
	}
	flags, positional := split(c)
	if len(m.Subcommand) > 0 {
		if len(positional) < len(m.Subcommand) || !slices.Equal(positional[:len(m.Subcommand)], m.Subcommand) {
			return false
		}
		positional = positional[len(m.Subcommand):]
	}
	for _, group := range m.Flags {
		if !slices.ContainsFunc(group, func(f string) bool { return flags[f] }) {
			return false
		}
	}
	if len(m.ArgsAny) > 0 && !slices.ContainsFunc(positional, func(a string) bool {
		// The patterns escape * so that it matches only a literal one.
		return matchAny(m.ArgsAny, normalizePath(a))
	}) {
		return false
	}
	if len(m.Upstream) > 0 && !slices.ContainsFunc(c.upstream, func(u string) bool { return slices.Contains(m.Upstream, u) }) {
		return false
	}
	if m.text != nil {
		all := strings.Join(slices.Concat(c.args, c.upstreamArgs), " ") + "\n" + c.input
		if !m.text.MatchString(all) {
			return false
		}
	}
	return true
}

// CommandHit is a rule matched by one command of a script.
type CommandHit struct {
	Rule *Rule
	// Command is the matching part of the script, as written.
	Command string
}

// MatchScript returns the dangerous commands a shell script would run, at most
// one hit per rule.
func (e *Engine) MatchScript(script string) []CommandHit {
	commands := parseScript(script)
	var hits []CommandHit
	seen := map[string]bool{}
	for _, c := range commands {
		var matched []*Rule
		for i := range e.rules {
			if r := &e.rules[i]; r.Command != nil && r.Command.matches(c) {
				matched = append(matched, r)
			}
		}
		for _, r := range matched {
			superseded := slices.ContainsFunc(matched, func(other *Rule) bool {
				return slices.Contains(other.Supersedes, r.ID)
			})
			if !superseded && !seen[r.ID] {
				seen[r.ID] = true
				shown := c.source
				// A rule about what is piped in is only clear with the pipe.
				if c.pipeline != "" && (len(r.Command.Upstream) > 0 || r.Command.text != nil) {
					shown = c.pipeline
				}
				hits = append(hits, CommandHit{Rule: r, Command: shown})
			}
		}
	}
	return hits
}
