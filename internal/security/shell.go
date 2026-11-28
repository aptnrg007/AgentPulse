package security

import (
	"path"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

const (
	// maxScript bounds what is parsed.
	maxScript = 64 << 10
	// maxDepth bounds scripts inside scripts, as in bash -c "bash -c ...".
	maxDepth = 4
)

// command is one program that a script would run.
type command struct {
	name string // base name of the program
	args []string
	// source is the text of the command as written.
	source   string
	pipeline string // the whole pipeline it is part of, if any
	// upstream names the programs piped into it, and upstreamArgs their
	// arguments.
	upstream, upstreamArgs []string
	input                  string   // heredoc or here-string
	redirects              []string // files redirected from or to
}

// parseScript lists the commands a shell script would run, looking inside
// wrappers such as sudo, xargs and bash -c. A script that does not parse yields
// nothing.
func parseScript(script string) []command {
	return parseDepth(script, 0)
}

func parseDepth(script string, depth int) []command {
	if len(script) > maxScript || depth > maxDepth {
		return nil
	}
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(script), "")
	if err != nil {
		return nil
	}

	upstream := map[*syntax.CallExpr][]*syntax.CallExpr{}
	input := map[*syntax.CallExpr]string{}
	redirects := map[*syntax.CallExpr][]string{}
	pipeline := map[*syntax.CallExpr]string{}
	var calls []*syntax.CallExpr
	syntax.Walk(file, func(node syntax.Node) bool {
		switch n := node.(type) {
		case *syntax.Stmt:
			if call, ok := n.Cmd.(*syntax.CallExpr); ok {
				for _, r := range n.Redirs {
					if r.Hdoc != nil {
						input[call] += wordText(r.Hdoc)
					} else if r.Op == syntax.WordHdoc {
						input[call] += wordText(r.Word)
					} else if r.Word != nil {
						redirects[call] = append(redirects[call], wordText(r.Word))
					}
				}
			}
		case *syntax.BinaryCmd:
			if n.Op == syntax.Pipe || n.Op == syntax.PipeAll {
				from := callsIn(n.X)
				for _, to := range callsIn(n.Y) {
					upstream[to] = append(upstream[to], from...)
					// The outermost pipe is visited first: it is the whole one.
					if pipeline[to] == "" {
						pipeline[to] = source(script, n)
					}
				}
			}
		case *syntax.CallExpr:
			if len(n.Args) > 0 {
				calls = append(calls, n)
			}
		}
		return true
	})

	var out []command
	for _, call := range calls {
		name, args := unwrap(words(call))
		if name == "" {
			continue
		}
		c := command{name: name, args: args, input: input[call], redirects: redirects[call],
			source: source(script, call), pipeline: pipeline[call]}
		for _, u := range upstream[call] {
			if from, fromArgs := unwrap(words(u)); from != "" {
				c.upstream = append(c.upstream, from)
				c.upstreamArgs = append(c.upstreamArgs, fromArgs...)
			}
		}
		out = append(out, c)
		if inner, ok := innerScript(c); ok {
			out = append(out, parseDepth(inner, depth+1)...)
		}
	}
	return out
}

func callsIn(node syntax.Node) []*syntax.CallExpr {
	var calls []*syntax.CallExpr
	syntax.Walk(node, func(n syntax.Node) bool {
		if call, ok := n.(*syntax.CallExpr); ok && len(call.Args) > 0 {
			calls = append(calls, call)
		}
		return true
	})
	return calls
}

func source(script string, node syntax.Node) string {
	from, to := int(node.Pos().Offset()), int(node.End().Offset())
	if from < 0 || to > len(script) || from > to {
		return ""
	}
	return script[from:to]
}

func words(call *syntax.CallExpr) []string {
	out := make([]string, len(call.Args))
	for i, w := range call.Args {
		out[i] = wordText(w)
	}
	return out
}

// wordText is a word as the program would receive it, except that expansions
// stay as written: $HOME, $(...).
func wordText(w *syntax.Word) string {
	if w == nil {
		return ""
	}
	var b strings.Builder
	var write func(parts []syntax.WordPart, quoted bool)
	write = func(parts []syntax.WordPart, quoted bool) {
		for _, part := range parts {
			switch p := part.(type) {
			case *syntax.Lit:
				b.WriteString(unescapeLit(p.Value, quoted))
			case *syntax.SglQuoted:
				b.WriteString(p.Value)
			case *syntax.DblQuoted:
				write(p.Parts, true)
			case *syntax.ParamExp:
				b.WriteByte('$')
				if p.Param != nil {
					b.WriteString(p.Param.Value)
				}
			case *syntax.CmdSubst:
				b.WriteString("$(...)")
			default:
				b.WriteString("...")
			}
		}
	}
	write(w.Parts, false)
	return b.String()
}

// unescapeLit removes the backslashes the shell would.
func unescapeLit(s string, quoted bool) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && (!quoted || strings.IndexByte("$`\"\\\n", s[i+1]) >= 0) {
			i++
			if s[i] == '\n' {
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// wrapper describes a command that runs the command given in its arguments.
type wrapper struct {
	valueFlags []string // flags followed by a value
	skip       int      // positional arguments before the command
	assigns    bool     // VAR=value may precede the command
}

var wrappers = map[string]wrapper{
	"sudo":    {valueFlags: []string{"-u", "-g", "-p", "-C", "-D", "-h", "-r", "-t", "-U", "--user", "--group"}, assigns: true},
	"doas":    {valueFlags: []string{"-u", "-C"}},
	"env":     {valueFlags: []string{"-u", "-C", "--unset", "--chdir"}, assigns: true},
	"xargs":   {valueFlags: []string{"-I", "-n", "-P", "-L", "-d", "-E", "-s", "-a"}},
	"nice":    {valueFlags: []string{"-n"}},
	"ionice":  {valueFlags: []string{"-c", "-n"}},
	"timeout": {valueFlags: []string{"-s", "-k", "--signal", "--kill-after"}, skip: 1},
	"nohup":   {}, "setsid": {}, "stdbuf": {}, "command": {}, "builtin": {}, "exec": {},
}

// unwrap returns the program a command line runs and its arguments.
func unwrap(argv []string) (string, []string) {
	for len(argv) > 0 {
		name := path.Base(argv[0])
		w, ok := wrappers[name]
		if !ok {
			return name, argv[1:]
		}
		rest := argv[1:]
		skip := w.skip
	flags:
		for len(rest) > 0 {
			a := rest[0]
			switch {
			case a == "--":
				rest = rest[1:]
				break flags
			case name == "command" && (a == "-v" || a == "-V"):
				return name, argv[1:] // only asks where a command is
			case slices.Contains(w.valueFlags, a):
				rest = rest[min(2, len(rest)):]
			case len(a) > 1 && a[0] == '-':
				rest = rest[1:]
			case w.assigns && strings.Contains(a, "="):
				rest = rest[1:]
			case skip > 0:
				skip--
				rest = rest[1:]
			default:
				break flags
			}
		}
		if len(rest) == 0 {
			return name, argv[1:]
		}
		argv = rest
	}
	return "", nil
}

var shells = []string{"sh", "bash", "zsh", "dash", "ksh"}

// innerScript is the script a command runs from its arguments.
func innerScript(c command) (string, bool) {
	if c.name == "eval" {
		return strings.Join(c.args, " "), len(c.args) > 0
	}
	if !slices.Contains(shells, c.name) {
		return "", false
	}
	sawC := false
	for _, a := range c.args {
		switch {
		case len(a) > 1 && a[0] == '-' && a[1] != '-':
			sawC = sawC || strings.ContainsRune(a, 'c')
		case strings.HasPrefix(a, "-"):
		case sawC:
			return a, true
		default:
			return "", false // a script file
		}
	}
	if !sawC && c.input != "" {
		return c.input, true // bash <<EOF
	}
	return "", false
}
