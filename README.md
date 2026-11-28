# AgentPulse

Local-first observability, analytics, and security monitoring for AI coding assistants. Track usage, execution activity, costs, and security risks. Claude Code is the first provider.

**Status:** pre-release, in early development. See [PLAN.md](PLAN.md).

## Build

Requires Go (see `go.mod`; older installs fetch the right toolchain automatically).

```sh
make build   # writes bin/agentpulse
make test
make lint    # needs staticcheck: go install honnef.co/go/tools/cmd/staticcheck@latest
```

## License

[Apache 2.0](LICENSE)
