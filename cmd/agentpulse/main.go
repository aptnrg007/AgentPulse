// Command agentpulse is local-first observability for AI coding assistants.
package main

import (
	"context"
	"io"
	"os"

	"github.com/aptnrg007/AgentPulse/internal/cli"
	"github.com/aptnrg007/AgentPulse/internal/hook"
	"github.com/aptnrg007/AgentPulse/internal/provider/registry"
)

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	// Everything under `hook` exits 0, even when misconfigured: a non-zero
	// exit would interfere with the agent.
	if len(args) > 0 && args[0] == "hook" {
		switch {
		case len(args) > 2 && args[1] == "record":
			hook.Record(ctx, args[2], args[3:], stdin, stdout)
		case len(args) > 1:
			if p, ok := registry.ByCommand(args[1]); ok {
				hook.Run(ctx, p, stdin, stdout)
			}
		}
		return 0
	}
	cmd := cli.New()
	cmd.SetArgs(args)
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	if err := cmd.ExecuteContext(ctx); err != nil {
		return 1 // cobra has already printed it
	}
	return 0
}
