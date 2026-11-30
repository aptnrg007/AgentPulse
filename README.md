<p align="center">
  <img src="docs/images/logo.png" alt="AgentPulse logo" width="640">
</p>

# AgentPulse

Local-first observability, analytics, and security monitoring for AI coding assistants. Track usage, execution activity, costs, and security risks. Claude Code and [Codex](docs/providers/codex.md) are supported.

**Status:** v0.2.0 is being prepared. Sessions, tool activity, token usage, cost estimates and security findings are recorded locally and readable from the command line and a dashboard. Findings are pattern matches, not protection. Nothing is blocked unless you turn on the [prompt policy](docs/security.md#the-prompt-policy), which is for Claude Code only.

Tried on Linux (WSL2) with Claude Code 2.1.332, in the terminal and VS Code, and with the Codex 0.172.0 VS Code extension. With Codex, a failed command is not yet told apart from a successful one, and file edits, approvals, interrupts and subagents have not been seen in a real session. On macOS only the automated tests have run. Antigravity CLI and Grok Build are not supported.

[Install](docs/install.md) · [Privacy](docs/privacy.md) · [Security](docs/security.md) · [Architecture](docs/architecture.md) · [Examples](examples/)

## Quick start

Requires Go (see `go.mod`; older installs fetch the right toolchain automatically) and Node.js with npm, to build the dashboard.

```sh
make build                   # writes bin/agentpulse
bin/agentpulse install       # registers hooks with every supported agent found
```

The hooks point at the binary's absolute path, so put it where it will stay before installing, and keep its name `agentpulse`. If you move it, run `install` again.

Then use Claude Code as usual, and look at what was recorded:

```sh
bin/agentpulse sessions list
bin/agentpulse sessions show <id>     # a prefix of the ID is enough
```

## Dashboard and usage

```sh
bin/agentpulse install claude --usage   # export token usage to AgentPulse
bin/agentpulse serve                    # prints the URL to open
```

With more than one agent recorded, the dashboard can filter by agent, and its **Agents** page compares them. What an agent does not report is shown as "not reported", never as zero.

Claude Code's usage arrives only while `serve` is running, from sessions started after the install; Codex reports it through its hooks. Costs are shown as estimates, never as billing: the agent's own figure where it gives one, and one priced from a table you can override in `~/.agentpulse/pricing.json`:

```json
{ "claude-example-1": { "input": 1, "output": 5, "cache_read": 0.1, "cache_write_5m": 1.25, "cache_write_1h": 2,
  "source_url": "https://…", "effective_date": "2026-01-01" } }
```

**Read [docs/privacy.md](docs/privacy.md) first.** By default, prompt text, shell commands and file paths are stored. Secret redaction is pattern-based and misses some common forms.

## Commands

| Command | What it does |
| --- | --- |
| `install [--dry-run] [--no-usage]` | Register the hooks with every supported agent found, and set up usage export |
| `uninstall [--dry-run]` | Remove AgentPulse's hooks from every agent's user settings |
| `install claude [--project] [--dry-run]` | Register the hooks, in user settings or `./.claude/settings.local.json` |
| `install claude --usage` | Also export token usage to `serve` (user settings only; restart running sessions) |
| `serve [--port 7777] [--otlp-port 4318]` | Dashboard and telemetry receiver on 127.0.0.1 |
| `uninstall claude [--project] [--dry-run]` | Remove only AgentPulse's hooks |
| `sessions list [--project] [--provider claude\|codex] [--since 7d] [--limit 20] [--all] [--json]` | Sessions, most recent first; `--all` includes ones in which nothing happened |
| `sessions show <id> [--json]` | One session and its timeline |
| `sessions export <id> [-o file]` | A session's events as JSON Lines |
| `sessions delete <id>` | Delete one session |
| `data clear`, `data vacuum` | Delete everything recorded; erase deleted data from the database |
| `events list [--session] [--kind] [--since] [--limit] [--json]` | Raw events |
| `status` | Store anything waiting in the spool and summarize |
| `doctor` | Check that recording works, with a fix for each problem |
| `policy show`, `policy set prompts skip\|warn\|block` | What happens to a prompt containing a secret (default: `skip`); also on the Settings page |
| `policy set notices on\|off` | A message inside the agent for high and critical findings (default: off) |
| `security scan` | Run the rules over what is recorded (stored commands and paths only) |
| `security findings list [--status] [--severity] [--session] [--since]` | Findings, most severe first |
| `security findings ack\|dismiss\|reopen <id>` | Triage a finding |
| `providers [--json]` | The supported agents and what each one reports |
| `config show`, `config path` | The effective configuration and its file |
| `config set capture.prompts true\|false` | Store prompt text or not; also on the dashboard's Settings page |

`install` backs the settings file up (`<file>.agentpulse-bak.<time>`, last five kept) before changing it. `--dry-run` shows the change as a diff.

## Investigating

In the dashboard: **Search** finds commands, paths, patterns and finding evidence across sessions. A finding links to its event in the session's timeline, and shows whether the call ran, failed, was rejected or has no result. A session page can export its events and, if it started in a git repository, show what changed.

## Security findings

The hook checks each tool call and prompt for dangerous commands, access to sensitive files and exposed secrets. The rules are TOML in [internal/security/rules](internal/security/rules); put your own in `~/.agentpulse/rules/*.toml`, where a rule with an existing `id` replaces it.

Known limits: only a shell command counts as running something; a forced push that names no branch is not flagged; neither is `--force-with-lease`; a command that does not parse is skipped.

## Configuration

Optional, in `~/.agentpulse/config.toml` (set `AGENTPULSE_HOME` to use another directory). These are the defaults:

```toml
[capture]
prompts = true        # store prompt text, redacted
tool_inputs = false   # store full tool inputs

[hook]
deadline_ms = 250
max_stdin_bytes = 4194304
scan_response_bytes = 262144

[sessions]
idle_timeout = "2h"   # an unfinished session this quiet is shown as abandoned

[retention]
days = 90             # sessions are deleted this long after their last event; 0 keeps all

[log]
level = "info"
```

Unknown keys are an error. If the file is broken, the hook falls back to the defaults and captures no content.

## Development

```sh
make test    # go test -race ./...
make web     # type-check and build the dashboard (part of make build)
make lint    # needs staticcheck: go install honnef.co/go/tools/cmd/staticcheck@latest
make perf    # the speed targets: hook p99 < 50 ms, 256 KB scanned in < 5 ms
make e2e     # drives the real claude CLI and uses your account
```

`go test ./... -update` rewrites golden files. How it fits together: [docs/architecture.md](docs/architecture.md).

## License

[Apache 2.0](LICENSE)
