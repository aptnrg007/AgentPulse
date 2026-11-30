# AgentPulse — Implementation Plan

Goal of v0.1.0: **a developer installs AgentPulse, uses Claude Code, and can see their sessions, tool activity, usage and security findings locally.**

The first target is narrower: **M1 is done when `agentpulse install claude` followed by a normal Claude Code session shows up in `agentpulse sessions list` and `agentpulse sessions show <id>`.**

Rules: one task at a time, tick it when its acceptance criteria pass, and **stop for review at the end of each milestone** (see CLAUDE.md).

Status: v0.2 in progress (see the end of this file). M5 tasks done; PR #4 awaits review and merge, then the user tags v0.1.0. M2 2.7 deferred. M0 recording gaps are still open (see docs/claude-integration.md).

---

## Architecture (target)

```
Claude Code ──hooks (stdin JSON)──▶ agentpulse hook ──insert──▶ SQLite (WAL) ◀──read── CLI
     │                                   │ on error                ▲   ▲
     │                                   ▼                         │   │
     │                              spool/*.jsonl ───replay────────┘   │ read/write
     │                                                                 │
     └──OTLP/HTTP (tokens, cost, model)──▶ agentpulse serve (M2) ──────┘──API/SSE──▶ Dashboard
```

- `agentpulse hook claude` is short-lived, runs once per hook event, and is the only Phase 1 writer.
- `agentpulse serve` (M2) is long-running: OTLP receiver, JSON API, SSE and the embedded dashboard.
- SQLite is the only place they meet. Collection never depends on `serve` running.

Packages, each created by the milestone that first needs it:

```
cmd/agentpulse/main.go
internal/config/           M1  paths, TOML config, validation
internal/event/            M1  v0 envelope, kinds, categories, IDs, JSON Schema
internal/privacy/          M1  secret detectors, redaction, capture policy
internal/provider/claude/  M1  payload types, adapter, settings install/uninstall, testdata/
internal/store/            M1  SQLite, migrations, queries, spool
internal/hook/             M1  hot path
internal/cli/              M1  cobra commands
internal/server/           M2  API, SSE, OTLP receiver, embedded web assets
internal/usage/            M2  rollups, pricing.json, estimates
internal/security/         M3  rules, shell parsing, findings
web/                       M2  React + Vite + TS
docs/                      architecture.md, event-schema.md, privacy.md, claude-integration.md
```

---

## M0 — Payload recording spike (1–2 days)

Purpose: replace assumptions with real payloads before any schema is final. Code in M0 may be throwaway, except the fixtures.

- [x] **0.1 Repo bootstrap.** `go mod init`, `cmd/agentpulse/main.go`, Makefile (`build`, `test`, `lint`), `.gitignore` (`bin/`, `*.db`), Apache 2.0 LICENSE (already in the initial commit), short README.
  - AC: `make build test lint` passes on an empty project.
- [x] **0.2 Recorder.** `agentpulse hook record` reads stdin (4 MB cap) and writes `$AGENTPULSE_HOME/raw/<hook_event_name>/<unix_ms>.json` containing `{"received_at": …, "claude_version": <from env if any, else null>, "payload": <raw>}`. It always exits 0 with empty stdout.
  - Also write `scripts/register-recorder.sh`, which prints (does not apply) the settings JSON registering the recorder for these 15 events: SessionStart, SessionEnd, UserPromptSubmit, PreToolUse, PostToolUse, PostToolUseFailure, PermissionRequest, PermissionDenied, SubagentStart, SubagentStop, Stop, StopFailure, PreCompact, PostCompact, Notification. Use matcher `"*"` where matchers apply, and exec form (`command` = absolute binary path, `args: ["hook","record"]`, `timeout: 5`).
  - AC: unit test covering stdin to file, oversized input truncation, and a garbage-input-still-exits-0 case.
  - **Human step:** I'll add the config to `~/.claude/settings.json` by hand and run 3 or more sessions: a normal edit/test loop, a subagent, a denied permission, a failing Bash command, `/clear`, `/compact`. I'll also record `claude --version`.
- [x] **0.3 Anonymizer.** `scripts/anonymize` (a Go program under `scripts/anonymize/`) copies `raw/` into `internal/provider/claude/testdata/<claude-version>/<event>/NN.json`. It replaces the home dir, username and hostname with placeholders, replaces prompt text and file contents with lorem text of the same length, keeps `tool_name`, the structure and IDs, and plants 3 fake secrets (an AWS-key-shaped string, a GitHub token and a PEM header) into one prompt and one Read response so later redaction tests have real-shaped inputs.
  - AC: `grep -r "<my username>"` over testdata finds nothing. At least one fixture exists per event type observed.
- [x] **0.4 OTel probe.** Write a throwaway `scripts/otlp-dump/`, an HTTP server on 127.0.0.1:4318 that accepts `/v1/logs` and `/v1/metrics` (protobuf, decoded with `go.opentelemetry.io/proto/otlp`) and prints attributes as JSON. Run Claude Code with these in user-scope settings `env`: `CLAUDE_CODE_ENABLE_TELEMETRY=1`, `OTEL_LOGS_EXPORTER=otlp`, `OTEL_METRICS_EXPORTER=otlp`, `OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf`, `OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4318`, `OTEL_LOGS_EXPORT_INTERVAL=2000`.
  - AC: save 2–3 anonymized OTLP samples to `internal/provider/claude/testdata/otel/`.
- [x] **0.5 Findings write-up.** Create `docs/claude-integration.md` with a table per event (fields actually seen, optional vs always present), plus answers to these questions:
  1. Does `session.id` in OTel equal the hook `session_id`?
  2. Does user-scope `env` enable telemetry?
  3. Does `api_request` carry `prompt.id`, `model` and all four token counts?
  4. What do `tool_response` shapes look like for Read, Write, Edit, Bash and Grep?
  5. Does PermissionRequest give any way to correlate with `tool_use_id`?
  6. Does PreToolUse fire for a tool the user then denies?
  7. Do running sessions pick up settings.json hook changes without a restart?
  - Propose any PLAN.md edits needed.

**⏸ STOP — review M0 findings before M1.**

---

## M1 — Collection foundation

### Event envelope (v0) — implement exactly this unless M0 says otherwise

```json
{
  "spec": "agentpulse.event/v0",
  "id": "evt_…",
  "time": "2026-11-28T10:30:25.412Z",
  "provider": { "name": "claude_code", "version": "2.1.301" },
  "session_id": "claude_code:<provider session id>",
  "project": { "id": "prj_…", "root": "/abs/path" },
  "kind": "tool.completed",
  "correlation": { "prompt_id": "…", "tool_use_id": "…", "agent_id": null, "agent_type": null },
  "tool": { "name": "Bash", "category": "shell", "target": "go test ./...", "mcp_server": null },
  "outcome": { "status": "ok", "duration_ms": 2840, "error": null },
  "privacy": { "content_captured": false, "redactions": 0, "detector_hits": [] },
  "provider_data": { "hook_event_name": "PostToolUse", "permission_mode": "default" }
}
```

- **Kinds:** `session.started`, `session.ended`, `prompt.submitted`, `tool.started`, `tool.completed`, `tool.failed`, `permission.requested`, `permission.denied`, `agent.started`, `agent.stopped`, `turn.completed`, `turn.failed`, `context.compacted`, `notification`, `provider.unknown`. From M2: `usage.api_request`, `permission.decided`.
- **Hook to kind mapping:** SessionStart→session.started, SessionEnd→session.ended, UserPromptSubmit→prompt.submitted, PreToolUse→tool.started, PostToolUse→tool.completed, PostToolUseFailure→tool.failed, PermissionRequest→permission.requested, PermissionDenied→permission.denied, SubagentStart→agent.started, SubagentStop→agent.stopped, Stop→turn.completed, StopFailure→turn.failed, PreCompact/PostCompact→context.compacted (`provider_data.phase` = pre or post), Notification→notification, anything else→provider.unknown.
- **Injected prompts (M0):** UserPromptSubmit also fires when a subagent reports back, with a prompt starting `<agent-message ` and the same `prompt_id` as the real one. It stays `prompt.submitted`, with `provider_data.injected = true` and a ULID, and is not counted in `prompt_count`.
- **Subagents (M0):** they run asynchronously, so time them from SubagentStart to SubagentStop, never from the Agent tool's `duration_ms`, and group the timeline by `agent_id`, not by order. A SubagentStop with an empty `agent_type` has no start: store it, but leave it out of agent counts and timelines.
- **Permissions (M0):** PermissionDenied fires for auto mode denials only, and a manual denial fires nothing, so a `tool.started` with no completion is shown as "no result", not as an error. PermissionRequest has no `tool_use_id`: link it to its call by `prompt_id`, `tool_name` and `target`.
- **Tool categories:** Bash→`shell`; Read→`file.read`; Write, Edit, MultiEdit, NotebookEdit→`file.write`; Grep, Glob→`search`; WebFetch, WebSearch→`web`; Task/Agent→`agent`; `mcp__*`→`mcp`; TaskCreate and similar→`task`; otherwise `other`.
- **`target`:** file tools give `file_path`. Shell gives the redacted `command` truncated to 512 bytes. Search gives the pattern (redacted). Web gives the URL host. MCP gives `server/tool`.
- **IDs:** for tool events, `evt_` + lowercase base32(sha256("claude_code|"+session+"|"+kind+"|"+tool_use_id))[:26]. For prompt.submitted that is not injected, use the same with `prompt_id`. For everything else, use a ULID. Deterministic IDs make a replayed spool idempotent.
- **Project:** walk up from `cwd` to the first directory containing `.git`; if none, use `cwd`. `id` = `prj_` + base32(sha256(abs root))[:16]. Compute this only on session.started, or when the session row has no project yet, and cache it on the session row. Never shell out to `git` in tool hooks.

### SQLite (migration 0001)

```sql
CREATE TABLE projects (
  id TEXT PRIMARY KEY, root_path TEXT NOT NULL UNIQUE, name TEXT,
  first_seen INTEGER NOT NULL, last_seen INTEGER NOT NULL
);
CREATE TABLE sessions (
  id TEXT PRIMARY KEY, provider TEXT NOT NULL, project_id TEXT REFERENCES projects(id),
  started_at INTEGER, ended_at INTEGER, last_event_at INTEGER NOT NULL,
  end_reason TEXT, status TEXT NOT NULL DEFAULT 'active',  -- active | ended | abandoned
  model TEXT, cwd TEXT, transcript_path TEXT, git_head_start TEXT, git_head_end TEXT,
  prompt_count INTEGER NOT NULL DEFAULT 0, tool_count INTEGER NOT NULL DEFAULT 0,
  error_count INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX sessions_project_time ON sessions(project_id, last_event_at);
CREATE INDEX sessions_time ON sessions(last_event_at);
CREATE TABLE events (
  id TEXT PRIMARY KEY, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  ts INTEGER NOT NULL, kind TEXT NOT NULL,
  tool_name TEXT, tool_category TEXT, tool_use_id TEXT, prompt_id TEXT, agent_id TEXT,
  target TEXT, status TEXT, duration_ms INTEGER,
  body TEXT NOT NULL,            -- full redacted envelope JSON
  ingested_at INTEGER NOT NULL
);
CREATE INDEX events_session_ts ON events(session_id, ts);
CREATE INDEX events_ts ON events(ts);
CREATE INDEX events_kind_ts ON events(kind, ts);
CREATE INDEX events_tool_use ON events(tool_use_id) WHERE tool_use_id IS NOT NULL;
```

Counters are incremented only when the event insert actually inserted a row (check `RowsAffected`), inside the same transaction. A session with no event for longer than `session_idle_timeout` (default 2h) and no session.ended is reported as `abandoned` at query time; it is not written. A session may have no start, no end or no model (hooks added mid-session, `/clear`, a killed process): the store and CLI must handle all three.

### Tasks

- [x] **1.1 Config and paths.** `internal/config`: resolve `AGENTPULSE_HOME`, load `config.toml` with defaults, reject unknown keys. Initial keys: `[capture] prompts = false, tool_inputs = false`, `[hook] deadline_ms = 250, max_stdin_bytes = 4194304, scan_response_bytes = 262144`, `[sessions] idle_timeout = "2h"`, `[log] level = "info"`. CLI: `agentpulse version`, `agentpulse config show`, `agentpulse config path`.
  - AC: table tests for defaults, overrides, unknown key error, and a bad duration error.
- [x] **1.2 Event package.** Types, kind and category constants, ID derivation, `Validate()`, and `docs/event-schema.md` + `internal/event/schema.json` (JSON Schema 2020-12).
  - AC: round-trip test. ID derivation is deterministic. Every fixture-derived envelope validates against schema.json (pick a small validator library or a hand-written check; ask before adding a dependency).
- [x] **1.3 Claude adapter.** `provider/claude`: decode the payload into typed structs that tolerate unknown fields. `Normalize(payload []byte, receivedAt time.Time) (event.Envelope, error)`. Pure: no I/O, no clock.
  - AC: golden test per fixture (`testdata/…/*.json` → `*.golden.json`). Unknown hook names give `provider.unknown`. `FuzzNormalize` runs 30 s without panics.
- [x] **1.4 Privacy.** `privacy.Scan(s string) []Hit` and `privacy.Redact(s string) (string, int)`.
  - Detectors: AWS access key ID, AWS secret in assignment context, GitHub tokens (ghp_, gho_, ghs_, github_pat_), Slack tokens, Stripe keys, Google API key, OpenAI/Anthropic-style keys (`sk-…`, `sk-ant-…`), JWTs, PEM private key blocks, DB URLs with an inline password (`postgres://u:p@`), generic `password|secret|token|api_key = <value>` with an entropy threshold. Write the rules in Go with clear IDs (`secret.aws_access_key`, …).
  - Redaction keeps the first 4 characters plus `…[REDACTED:<rule>]` for formats with a public prefix (cloud and API tokens, JWTs, PEM headers). For passwords, generic assignments, URL passwords, bearer tokens and AWS secret keys it keeps nothing, so no secret characters reach disk (decided during M1).
  - The capture policy applies config to the envelope: it drops prompt and tool-input content unless enabled, scans `tool_response` up to `scan_response_bytes`, and records `detector_hits` (rule IDs and counts only), never the content.
  - AC: `testdata/secrets.txt` with 50+ positive lines and `testdata/benign.txt` with 50+ negatives (UUIDs, git SHAs, base64 images, lockfile hashes). 100% of positives redacted, at most 5% false positives. Benchmark: Scan on 256 KB under 5 ms.
- [x] **1.5 Store.** `store.Open(ctx, path)` sets pragmas and runs migrations. `store.Ingest(ctx, env)` upserts the project and session, inserts the event (`INSERT OR IGNORE`), and updates counters and session fields (started_at, ended_at, end_reason, model, cwd, transcript_path, last_event_at) in one transaction. Spool: `AppendSpool(env)` uses `O_APPEND` plus `flock`; `ReplaySpool(ctx)` ingests and then deletes fully replayed files, keeping a file on partial failure. Queries for the CLI: list sessions (filters: project, since, status, limit), get a session, list events (filters: session, kind, since, limit).
  - AC: 50 goroutines and, separately, 20 OS processes (test helper binary) each ingest 50 events, giving exactly the expected rows and counters with no `SQLITE_BUSY` surfacing. Replaying the same spool twice gives the same row count. Migrations are idempotent.
- [x] **1.6 Hook hot path.** `agentpulse hook claude`: `recover`, context deadline, read stdin with the cap, Normalize, privacy policy, Ingest; on any error or deadline, AppendSpool; on spool failure, log and give up. Opportunistically replay at most 1 spool file per run when `spool/` is non-empty and time remains (under 100 ms left: skip). Always exit 0 and never print. Delete the M0 `hook record` command and `scripts/register-recorder.sh`.
  - AC: integration test feeding every fixture through the real binary. A benchmark harness `scripts/bench-hook.sh` runs 1000 sequential invocations with the largest PostToolUse fixture and reports p50/p95/p99; the target is **p99 < 50 ms**, recorded in docs/claude-integration.md. With the DB file made read-only, events land in the spool; after restoring permissions, the next hook run or `agentpulse status` replays them. A grep over the DB, spool and logs for the 3 planted secrets finds nothing.
- [x] **1.7 Install and uninstall.** `agentpulse install claude [--project] [--dry-run]` and `agentpulse uninstall claude [--project] [--dry-run]`.
  - Targets: user scope `~/.claude/settings.json`; with `--project`, `./.claude/settings.local.json`. Respect `CLAUDE_CONFIG_DIR` if set.
  - Splice the file's bytes with a small stdlib editor so unrelated bytes stay untouched (not gjson/sjson: sjson reformats what it inserts and cannot restore the original, found in M1). Add one handler group per event: matcher `"*"` for tool events and omitted for the others, exec form with the absolute path from `os.Executable()` (symlinks resolved), `args: ["hook","claude"]`, `timeout: 5`.
  - Ownership: a handler is AgentPulse's if its `command` basename is `agentpulse` and its args start with `hook`. Uninstall removes only those handlers, drops groups and event keys that become empty, and removes `hooks` only if it becomes empty.
  - Safety: refuse on invalid JSON; back up to `<file>.agentpulse-bak.<unix>` (keep the last 5); write temp then rename, keeping file mode; re-read and verify after writing; abort if the file's mtime changed between read and write. `--dry-run` prints a unified diff. Install is idempotent (a second run reports "already installed").
  - AC: golden tests with these fixtures: missing file, `{}`, existing user hooks on the same events, existing AgentPulse hooks with an old binary path (install updates the path), unusual key order with nested objects, malformed JSON (refused). An install-then-uninstall round trip on each valid fixture is byte-identical to the original.
- [x] **1.8 Read CLI and health.**
  - `sessions list [--project] [--since 7d] [--limit 20] [--json]` shows: started, duration, project name, status, prompts, tools, errors, model, short id.
  - `sessions show <id-or-prefix> [--json]` shows a header plus a timeline (`HH:MM:SS  kind  tool  target  status  duration`), with subagent events indented (grouped by `agent_id`).
  - `events list [--session] [--kind] [--since] [--limit] [--json]`.
  - `status` replays the spool, then shows the DB path and size, event and session counts, the last event time, the spool backlog, and whether hooks are installed.
  - `doctor` runs checks with ✓/✗ and a fix hint: binary path in settings exists and matches; all 15 events registered; `disableAllHooks` not true in user, project or local settings; managed settings `allowManagedHooksOnly` (check the platform paths and warn); DB `PRAGMA quick_check`; spool backlog; last event older than 7 days (warn); `claude --version` vs the newest fixture version (warn if newer).
  - AC: golden output tests on a seeded DB. Each doctor failure mode has a test that produces a ✗.
- [x] **1.9 End-to-end.** `scripts/e2e.sh` creates a temp git repo with a small Go file, runs `agentpulse install claude --project`, runs `claude -p "Read main.go, add a comment, then run go vet"` with `--permission-mode acceptEdits` and the needed allowed tools, then asserts via `agentpulse events list --json` that session.started, prompt.submitted, at least one tool.started/tool.completed pair with the same tool_use_id, a file.write event and a turn.completed exist. Then uninstall and confirm the settings file is restored.
  - Also run the same prompt 5 times with hooks and 5 times without, and report the median wall-time difference.
  - AC: passes locally. Results go in docs/claude-integration.md.
- [x] **1.10 Docs.** README quick start (install, run Claude, `sessions list`), `docs/privacy.md` (what is captured by default, what's opt-in, what is never stored), and a short `docs/architecture.md`.

**⏸ STOP — milestone review.** Demo: install, real session, `sessions show`.

---

## M2 — `serve`, usage and dashboard (detailed at the M1 review)

- [x] 2.1 `agentpulse serve [--port 7777]`: 127.0.0.1 only, random access token printed as a URL, graceful shutdown, spool replay on start.
- [x] 2.2 OTLP/HTTP receiver on 127.0.0.1:4318 (`/v1/logs`, `/v1/metrics`, protobuf): map `claude_code.api_request` into the `api_requests` table (migration 0002, keyed by `request_id`) and `claude_code.tool_decision` into `permission.decided` events. Ignore everything else. The event name is in the `event.name` attribute, not the record's `event_name`, and numbers may arrive as strings. A `reject` decision, the only signal for a manual denial, is still unobserved.
- [x] 2.3 `install claude --usage` writes the OTel env vars into settings `env` (same surgical editing rules); uninstall removes only those keys. It uses the logs-specific variables so that other telemetry is not redirected, and refuses `--project`: Claude Code ignores exporter variables in project settings. Say that running sessions need a restart before usage is collected.
- [x] 2.4 `internal/usage`: daily and weekly rollups by model, project and session. Embedded `pricing.json` (per-model input, output, cache-read and cache-write $/MTok, `source_url`, `effective_date`) with a user override at `$AGENTPULSE_HOME/pricing.json`. Two figures, both labelled: "Claude Code-reported estimate" (sum of `cost_usd`) and "pricing-table estimate". Show coverage: sessions with versus without usage data.
- [x] 2.5 JSON API: `/api/overview`, `/api/sessions`, `/api/sessions/:id`, `/api/sessions/:id/events`, `/api/usage`, `/api/events/stream` (SSE). Typed, with a generated TS types file or a hand-kept `web/src/types/api.ts`.
- [x] 2.6 `web/`: Overview, Sessions (searchable list), Session detail (timeline with expandable events and filters), Usage (daily chart, model distribution, tokens, estimated cost). Loading, empty and error states. Recharts.
- [ ] 2.7 Optional, behind `[usage] transcript_backfill = true`: parse `transcript_path` JSONL for sessions with no OTel data. Rows get `source = 'transcript'` and are labelled in the UI.
- AC: a week of activity is understandable without the CLI. Token totals match Claude Code's `/cost` within 1% for sessions recorded while `serve` was running.

**⏸ STOP — milestone review.**

## M3 — Security engine

- [x] **3.1 Rules and commands.** Rules in embedded `rules/*.toml`, overridable: `id`, `category` (secret | dangerous_command | sensitive_file), `severity` (critical | high | medium | low | info), `applies_to` (tool categories), `match` (command AST pattern | path glob | detector id), `remediation`. Parse shell commands with `mvdan.cc/sh/v3/syntax`, including `bash -c`, `sh -c`, `&&`/`;`/pipes, `xargs`, `sudo` and `env` prefixes. Initial rules: `rm -rf` on `/`, `~`, `$HOME` or `*` (critical) and on other paths (medium); `git push --force`/`-f` to main/master (high); `git reset --hard` and `git clean -fdx` (medium); `terraform destroy`, `kubectl delete`, `DROP DATABASE|TABLE` via psql/mysql/sqlite3 (high); `chmod -R 777` (medium); `curl|wget … | sh` (high).
- [x] **3.2 Findings in the hook.** Context: only `shell` `tool_input.command` counts as execution. The same text in Write/Edit content is at most `info`. Sensitive paths: `.env*`, `~/.ssh/*`, `~/.aws/credentials`, `~/.config/gcloud/*`, `~/.kube/config`, `*.pem`, `*.key`, `id_rsa*`, `.npmrc`, `.pypirc`, `.netrc`. Findings are created at ingest in the hook (rules are cheap), travel in the envelope so the spool keeps them, and are stored in the `findings` table (migration 0003). The fingerprint is HMAC-SHA256 with a per-install key in `$AGENTPULSE_HOME/key`, over the rule and the tool call, so that a rescan arrives at the same one.
- [x] **3.3 CLI.** `security scan` (re-run rules over history, idempotent; it sees only what is stored: redacted targets, cut at 512 bytes, and detector counts, and says so), `security findings list|ack|dismiss`.
- [x] **3.4 Dashboard.** The Security page and its API, read-only.
- AC: a session that reads a planted `.env` and runs `git push --force origin main` yields the expected findings, with no raw secret anywhere (grep test over DB, spool and logs). The same strings written into a fixture file stay `info`.

**⏸ STOP — milestone review.**

## M4 — Investigation

- [x] **4.1 Session diff.** Record the repository root and `git rev-parse HEAD` in SessionStart (within the deadline) and on every Stop, so the end is the last turn's; never in tool hooks or SessionEnd. On demand, the UI shows the committed changes from start to end and, labelled as current state, the uncommitted changes and untracked file names. Diffs are redacted, omit sensitive files and are never stored.
- [x] **4.2 Search.** FTS5 index over `target` and finding evidence; timeline filters (kind, tool, severity, project, date, session).
- [x] **4.3 Investigation.** Finding to event to surrounding context navigation, with each finding's outcome (ran, failed, rejected, no result); session export as JSONL of envelopes.

**⏸ STOP — milestone review.**

## M5 — Hardening and v0.1.0

- [x] **5.1 Data lifecycle.** Retention (`[retention] days = 90`, 0 keeps everything; pruning at most once per day from the hook or serve), `sessions delete <id>`, `data clear` (with confirmation), `data vacuum`. Deleted text must be gone from the database files. Events get a permanent sequence number first, since VACUUM may renumber implicit row IDs.
- [x] **5.2 Robustness.** Recovery tests (corrupt spool line, DB locked, disk full simulation), a performance test in CI, config validation messages.
- [x] **5.3 Release preparation.** GitHub Actions testing Linux and macOS; goreleaser for darwin and linux, amd64 and arm64, with checksums, checked locally without publishing; install docs, security docs, example configs. The user tags v0.1.0.

---

## Defaults chosen for open decisions (revisit at reviews)

| Decision | Default | Revisit when |
| --- | --- | --- |
| Sync or async hooks | Sync with a 250 ms internal deadline | M1 benchmark p99 > 50 ms |
| Usage when `serve` is down | Lost, coverage shown in the UI; transcript backfill optional | M2 review |
| Persist tool_response | Never; scan transiently | — |
| Snapshot uncommitted work (`git stash create`) | Off | M4 |
| Project identity | Git root path | Users move repos |
| Install mechanism | settings.json edits; Claude Code plugin in v0.2 | After v0.1 |
| Windows | Unsupported in v0.1 | After v0.1 |

---

# v0.2: several providers

Approved plan. v0.2 delivers Claude Code and Codex. **Antigravity CLI and Grok
Build moved to v0.3** (decided with the user, 2026-11-30): neither is installed,
and both need recordings first. No
Gemini CLI adapter: Google's docs say it was replaced by Antigravity CLI for free
and Google One users. Agent Client Protocol is rejected for Grok: it drives
sessions, and passive observation is not documented. Only recorded behaviour
counts; documentation is a lead.

**Compatibility:** existing Claude installs keep working with no reinstall;
`hook claude` and the CLI names stay; v0.1 events and spool files are still read.

## P0 — Record real payloads

- [x] **P0.1 Recorder.** `agentpulse hook record <provider> [--reply JSON]`: writes the payload to `$AGENTPULSE_HOME/raw/<provider>/<event>/`, with every string redacted first, and the names of the provider's environment variables. Exit 0; stdout only what `--reply` says. A script prints each provider's registration.
- [x] **P0.2 Recordings.** Codex only; Antigravity and Grok moved to v0.3.
- [x] **P0.3 Fixtures and findings** (Codex only). Anonymize into `internal/provider/<id>/testdata/<version>/`; write `docs/providers/<name>.md`. Answer: neutral stdout per event (Antigravity especially); token semantics against a total; trust; whether Grok runs Claude's hooks and how its payload is told apart.

## P1 — Provider architecture

- [x] **P1.1** `internal/settings`: the JSON splicer, diff and backup/atomic write, moved out of the Claude adapter.
- [x] **P1.2** `internal/provider` with a static registry; Claude behind it; one shared hook pipeline; `install`, `status` and `doctor` by provider.
- [x] **P1.3** Grok guard: `hook claude` records nothing for a Grok payload. Built from xAI's documentation; P0.3 must confirm it on a real session.
- AC: existing tests and golden files pass unchanged; a v0.1.0 install still records. Met: golden files are unchanged and a v0.1.0 binary upgraded in place kept recording. Test code changed only where functions moved or `Run` gained its provider.
- Left until a second provider needs it: the Claude field names in `security.Capture` (P3), the telemetry parser in `serve` (v0.3, with Grok), `Reply` (when an agent needs one).

## P2 — Schema v1, database, capabilities

**One schema and one set of tables for every agent, never one per agent.** Each
record says which agent (`provider.name`, such as `claude_code`), which model
vendor and model (`anthropic`, `claude-opus-5-5`) and which tool. The vendor is
the model's maker, which need not be the agent's. It is absent when the model is
unknown or not recognised.

- [x] **P2.1** `agentpulse.event/v1`, additive: `event_name`, `model {vendor, name}`, `usage`, kinds `model.requested` and `model.completed`; readers accept v0 and v1. `input` means uncached input. `outcome` is omitted when unknown.
- [x] **P2.2** Migration 0007: `api_requests` gains `provider`, `reasoning_tokens`, `source`, nullable token columns, key (provider, request_id); index sessions by provider. Upgrade test from a v0.1.0 database and spool.
- [x] **P2.3** Capabilities (yes, partial or no, per provider and version): `agentpulse providers`, `GET /api/providers`, `doctor`.

## Added scope: install once, store prompts, enforce, notify

Decided with the user (2026-11-29): one machine, the user's own; nothing is sent
off it. Prompt text is stored, redacted, with a setting to turn that off.
Approved. The CLAUDE.md changes below are applied; each applies to the code once its task lands.

Order from here: A1, A2, P3, A3, A4, then P6, P7. (P4 and P5 moved to v0.3.)

## A1 — One-command install and inventory

- [x] **A1.1** `agentpulse install` with no agent: find the supported agents on this machine, show the changes, add hooks to each, and say what is left to do (Codex needs approval in `/hooks`; Claude usage needs `serve`). `--dry-run`; `uninstall` likewise. `install <agent>` stays.
- [x] **A1.2** Record the workstation (host name, OS, architecture), agent versions, and which hooks were added, where and when. Shown by `status` and the API.

## A2 — Store prompt text

- [x] **A2.1** Detect piped and word-only passwords, before prompts are stored.
- [x] **A2.2** `capture.prompts` defaults to **true**: text is redacted before any write. `capture.prompts = false` stops it. Tool inputs and outputs stay off by default. `install` and `status` say whether prompts are being stored, so an upgrade does not start silently. A broken `config.toml` stores nothing.
- [x] **A2.3** The setting can be changed from the CLI (`config set capture.prompts`) and the dashboard. Both edit that line of `config.toml`, keeping the rest.
- Limit to tell the user: redaction is by pattern and misses some forms, such as a password mentioned in words, so a stored prompt can contain a secret.

## A3 — Prompt policy

- [x] **A3.1** Mode `skip` (default), `warn` or `block`, applied when a secret is detected in a submitted prompt. `agentpulse policy show` and `policy set prompts <mode>`, kept in AgentPulse's own `policy.toml`.
- [x] **A3.2** The hook replies per agent: Claude Code; Codex after P3. The reply never quotes the secret. The finding records what was done. Decided in the hook, without the database.
- [x] **A3.3** Prove each on a real install before offering it: what a blocked prompt leaves in the transcript, history and context, and where a warning appears. A capability says which agents can block; others stay observe-only.
- Fails open: if AgentPulse errs or runs out of time, the prompt goes through. The whole prompt must be scanned in `block` mode, not only the first bytes.
- Not a guarantee: patterns miss things, and the user can remove the hooks. Blocking happens after Enter, before the model processes the prompt.
- Later, not in v0.2: blocking tool calls.

- [x] **A3.4** The policy can be set from the dashboard's Settings page (brought forward from P6).

## A4 — Notifications

- [ ] **A4.1** First version: a message inside the agent for new high and critical findings, where the event is shown to honour one, plus the existing findings list. **Off until turned on** (decided with the user, 2026-11-29). On a tool call about to run and a submitted prompt; findings seen only in tool output are not announced. Desktop notifications, Slack, email and webhooks are not in v0.2.

## CLAUDE.md changes to apply with approval

- Rule 1: the hook may reply to **block or warn on a prompt, only under a policy the user turned on**. It still always exits 0, and never approves anything or decides about a tool call.
- Rule 5: prompt text is stored, redacted, unless turned off. Tool inputs and outputs are as before.
- `docs/security.md` and `docs/privacy.md` change to match.


## P3 — Codex

`$CODEX_HOME/hooks.json`, command as one quoted string, trust through `/hooks`
(never bypassed), usage from `PostModelRequest`, file paths and written lines from
`apply_patch`, reduced capabilities for older versions.

- [x] **P3.1** Shared hook-file editing, salvage and file-input reading.
- [x] **P3.2** Adapter, install, diagnostics and capabilities, from one recorded session (8 events) and OpenAI's schemas.
- [x] **P3.3** Token usage into the common tables; OpenAI list prices for estimates.
- [ ] **P3.4** A live session with the installed hooks. Partly done 2026-11-30: install, approval, the VS Code extension, shell calls and usage work; a failed command looks like a success. Seen later that day, through stored events: approval, denial, `apply_patch`, interrupt, subagent, `/compact`; categories and capabilities corrected. Still to do: raw payloads as fixtures, and what a failed command sends.
- Later: warn, block and notices for Codex.

## P6 — Dashboard

Provider filter and badges, comparison, usage by provider and model. A value a
provider does not report shows as "not reported", never 0.

- [x] **P6.1** Agent filter (API, CLI, header), comparison API and page, usage by agent and model, one estimate figure that says what it is made of, a `tool_outcomes` capability.
- [ ] **P6.2** The user checks the pages in a browser. The Search page filters by agent too.

## P7 — Docs, e2e, release

Per-provider docs and `make e2e PROVIDER=…`; the user tags v0.2.0.

**⏸ STOP after each milestone for review.**

# v0.3: more agents (not started)

Moved from v0.2. Each needs the agent installed and real payloads recorded before
any code. P0's open questions for them: the neutral reply (Antigravity
especially), token counts, trust, and whether Grok runs Claude's hooks and how
its payload is told apart. The Grok guard on `hook claude` ships in v0.2,
unconfirmed.

## Antigravity CLI

`~/.gemini/config/hooks.json`, one named entry. **Gate:** no registration until a
neutral reply is proven; never a decision; without one, `PreToolUse` is left out.
No tokens, tool output or session end. `lastUserInput` is dropped unless prompts
are captured.

## Grok Build (go/no-go from its recordings)

`~/.grok/hooks/agentpulse.json`; usage from its OpenTelemetry logs (alpha).
The database allows a token count to be unknown; the Go fields are plain
numbers, and must become optional if Grok leaves one out.

Also to check, from their documentation only: GitHub Copilot in VS Code, which
reads a repository's `.claude/settings*.json` and so might be recorded as Claude
Code after `install claude --project`; and Cursor, whose permission hooks need a
decision and so cannot be observed without giving one.

