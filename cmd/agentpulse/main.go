// Command agentpulse is local-first observability for AI coding assistants.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/aptnrg007/AgentPulse/internal/hook"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stderr))
}

func run(args []string, stdin io.Reader, stderr io.Writer) int {
	// Everything under `hook` exits 0, even when misconfigured: a non-zero
	// exit would interfere with Claude Code.
	if len(args) > 0 && args[0] == "hook" {
		if len(args) > 1 && args[1] == "record" {
			hook.RunRecord(stdin)
		}
		return 0
	}
	fmt.Fprintln(stderr, "usage: agentpulse hook record")
	return 2
}
