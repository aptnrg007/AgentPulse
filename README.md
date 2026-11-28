# AgentPulse

Local-first observability, analytics, and security monitoring for AI coding assistants. Track usage, execution activity, costs, and security risks. Claude Code is the first provider.

**Status:** pre-release. Sessions and tool activity are recorded and readable from the command line. Usage and cost tracking, the dashboard and security findings are not built yet; see [PLAN.md](PLAN.md). Linux and macOS only; so far tried on Linux (WSL2) with Claude Code 2.1.332.

## Quick start

Requires Go (see `go.mod`; older installs fetch the right toolchain automatically).

```sh
make build                       # writes bin/agentpulse
bin/agentpulse install claude    # registers hooks in ~/.claude/settings.json
```

The hooks point at the binary's absolute path, so put it where it will stay before installing, and keep its name `agentpulse`. If you move it, run `install` again.

Then use Claude Code as usual, and look at what was recorded:

```sh
bin/agentpulse sessions list
bin/agentpulse sessions show <id>     # a prefix of the ID is enough
```

**Read [docs/privacy.md](docs/privacy.md) first.** By default, shell commands and file paths are stored. Secret redaction is pattern-based and misses some common forms.

## Commands

| Command | What it does |
| --- | --- |
| `install claude [--project] [--dry-run]` | Register the hooks, in user settings or `./.claude/settings.local.json` |
| `install claude --usage` | Also export token usage to `serve` (user settings only; restart running sessions) |
| `serve [--port 7777] [--otlp-port 4318]` | Dashboard and telemetry receiver on 127.0.0.1 |
| `uninstall claude [--project] [--dry-run]` | Remove only AgentPulse's hooks |
| `sessions list [--project] [--since 7d] [--limit 20] [--json]` | Sessions, most recent first |
| `sessions show <id> [--json]` | One session and its timeline |
| `events list [--session] [--kind] [--since] [--limit] [--json]` | Raw events |
| `status` | Store anything waiting in the spool and summarize |
| `doctor` | Check that recording works, with a fix for each problem |
| `config show`, `config path` | The effective configuration and its file |

`install` backs the settings file up (`<file>.agentpulse-bak.<time>`, last five kept) before changing it. `--dry-run` shows the change as a diff.

## Configuration

Optional, in `~/.agentpulse/config.toml` (set `AGENTPULSE_HOME` to use another directory). These are the defaults:

```toml
[capture]
prompts = false       # store prompt text
tool_inputs = false   # store full tool inputs

[hook]
deadline_ms = 250
max_stdin_bytes = 4194304
scan_response_bytes = 262144

[sessions]
idle_timeout = "2h"   # an unfinished session this quiet is shown as abandoned

[log]
level = "info"
```

Unknown keys are an error. If the file is broken, the hook falls back to the defaults, which capture no content.

## Development

```sh
make test    # go test -race ./...
make lint    # needs staticcheck: go install honnef.co/go/tools/cmd/staticcheck@latest
make e2e     # drives the real claude CLI and uses your account
```

`go test ./... -update` rewrites golden files. How it fits together: [docs/architecture.md](docs/architecture.md).

## License

[Apache 2.0](LICENSE)
