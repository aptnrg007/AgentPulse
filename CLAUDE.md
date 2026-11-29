# AgentPulse

Local-first observability, analytics and security monitoring for AI coding assistants. Claude Code was the first provider; v0.2 adds Codex, Antigravity CLI and, if validated, Grok Build.
The full task plan is in `PLAN.md`. Read it at the start of every session and work on the current milestone only.

## How to work in this repo

- Work one task at a time, in PLAN.md order. Before coding a task, state the plan briefly. After it, run `make test lint` and tick the task's checkbox in PLAN.md.
- **Stop at the end of every milestone.** Summarize what was built, what was learned, and any changes PLAN.md needs, then wait for review. Do not start the next milestone on your own.
- If real behaviour contradicts PLAN.md (a field is missing, a hook doesn't fire, a number is off), stop and report it. Don't quietly work around it. Record confirmed facts in `docs/claude-integration.md`.
- Keep abstractions earned. Create no package, interface or config option before a task needs it. Provider-specific logic lives in `internal/provider/<name>/` behind the interface in `internal/provider`; analytics and security logic is never duplicated per provider. Capabilities are declared, not assumed, and nothing a provider does not report is ever filled in.
- Prefer small, readable code over dependencies that do the interesting work. Allowed dependencies: `modernc.org/sqlite`, `github.com/spf13/cobra`, `github.com/BurntSushi/toml`, `github.com/oklog/ulid/v2`, `github.com/tidwall/sjson` + `github.com/tidwall/gjson`, and later `mvdan.cc/sh/v3` and `go.opentelemetry.io/proto/otlp`. Ask before adding anything else.

## Non-negotiables

1. **Never break the agent being observed.** `agentpulse hook` always exits 0, finishes within its 250 ms internal deadline, and never panics: wrap it in `recover`. It writes to stdout only what a provider requires, proven on a real install: a neutral reply, or, only under a policy the user turned on, a block or warning for a prompt, or a notice about a finding. A notice is a message to the user and carries no decision. By default it writes nothing for Claude Code. It never approves anything and never decides about a tool call.
2. **No raw secrets on disk.** Redaction happens in the hook process before any write: database, spool, logs or fixtures. Logs never contain payloads.
3. **Never rewrite the user's settings file wholesale.** Edit it surgically with key order preserved, back it up first, write atomically, and remove only AgentPulse-owned handlers. Never round-trip settings through `map[string]any`.
4. **Local only.** No network calls except the loopback listener of `serve` (127.0.0.1).
5. **Prompt text is stored redacted** unless `capture.prompts = false`. Tool inputs and outputs are never persisted unless content capture is explicitly enabled in config. Tool outputs are scanned transiently and never stored.
6. **Estimates are labelled as estimates.** Never present cost as billing.

## Tech and conventions

- Go (latest stable), a single static binary, no cgo. Use `log/slog` (JSON to `~/.agentpulse/logs/`), `context` everywhere, and wrapped errors (`fmt.Errorf("…: %w", err)`).
- Data directory: `$AGENTPULSE_HOME`, default `~/.agentpulse/` (`agentpulse.db`, `config.toml`, `spool/`, `logs/`, `raw/`). Tests always set `AGENTPULSE_HOME` to a temp dir and must never touch the real `~/.claude` or `~/.agentpulse`.
- SQLite: WAL, `busy_timeout=2000`, `foreign_keys=ON`. Migrations are embedded `internal/store/migrations/NNNN_name.sql`, applied via `PRAGMA user_version`. Timestamps are unix milliseconds UTC as `INTEGER`.
- Tests sit beside the code; fixtures go in `testdata/`. Golden files are updated with `go test ./... -update`. Use table-driven tests.
- Frontend (from M2): `web/` with React, Vite and TypeScript strict, built into `internal/server/dist` and embedded with `go:embed`.
- Commits: one per task, message `M1.4: privacy redaction and detectors`.

## Commands

- `make build` writes `bin/agentpulse`
- `make test` runs `go test -race ./...`
- `make lint` runs `go vet ./...` and `staticcheck ./...` (install it if missing)
- `make e2e` runs `scripts/e2e.sh`; it needs a logged-in `claude` CLI and is never part of `make test`

## Key facts about Claude Code (verify against fixtures; the fixtures win)

- Hooks get JSON on stdin. Common fields: `session_id`, `prompt_id`, `transcript_path`, `cwd`, `permission_mode`, `hook_event_name`, plus `agent_id`/`agent_type` inside subagents. There is **no timestamp**, so stamp the time on receipt.
- **No token usage in hooks.** Usage comes from Claude Code's OpenTelemetry export (`claude_code.api_request` events: model, token counts, `cost_usd`, `session.id`, `prompt.id`) in M2.
- Exec-form hook config is supported: `{"type":"command","command":"/abs/path/agentpulse","args":["hook","claude"],"timeout":5}`.
- SessionEnd hooks share a 1.5 s budget. Don't run `git` or anything else slow there.
- `/clear` and fork start a new `session_id` with no parent pointer.
