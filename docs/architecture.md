# Architecture

```
Claude Code ──hook (JSON on stdin)──▶ agentpulse hook claude ──▶ SQLite ◀── agentpulse CLI
                                            │ database fails          ▲
                                            ▼ or deadline near        │
                                       spool/*.jsonl ──── replay ─────┘
```

Claude Code starts one short-lived `agentpulse hook claude` per event. Recording
does not depend on anything else running.

`agentpulse serve` is optional and long-running. SQLite is the only place it
meets the hooks.

```
Claude Code ──telemetry (OTLP/HTTP)──▶ serve :4318 ──▶ SQLite ──▶ serve :7777 ──API, events──▶ dashboard
```

## The hook

1. Read stdin, up to `max_stdin_bytes`.
2. The provider named on the command line turns the payload into an envelope
   ([event-schema.md](event-schema.md)). Pure. A payload from another agent that
   runs this one's hooks is dropped here.
3. `privacy.Apply`: redact, drop content that is not captured, scan and discard
   tool output. Nothing is written before this step, and the store rejects an
   envelope that skipped it.
4. `security`: findings from the input as it was before redaction, stored only
   redacted. A failure here never costs the event.
5. `store.Ingest`: one transaction for the project, session, event and counters.
6. If time remains, replay one spool file.

It always exits 0. It writes to stdout only to warn about or block a submitted
prompt under `policy.toml`, deciding before it touches the database. A blocked
prompt gets an ID of its own, since the next one may reuse the agent's prompt ID.
Otherwise it writes nothing to stdout. It has `deadline_ms` in total and
keeps part of that back: if the database has not accepted the event by then, the
event goes to the spool.

Events with a natural key have IDs derived from it, so storing one twice changes
nothing. That makes replaying the spool safe.

## Packages

| Package | Holds |
| --- | --- |
| `cmd/agentpulse` | dispatch: `hook` first, everything else to the CLI |
| `internal/config` | data directory and `config.toml` |
| `internal/event` | envelope, IDs, JSON Schema |
| `internal/privacy` | detectors, redaction, capture policy |
| `internal/provider` | what AgentPulse needs from an agent; `registry` lists them |
| `internal/provider/claude` | Claude Code: payload adapter, hook registration, diagnostics, fixtures |
| `internal/settings` | editing an agent's JSON settings without rewriting them |
| `internal/store` | SQLite, migrations, queries, spool |
| `internal/hook` | the hot path |
| `internal/security` | rules, shell parsing and findings |
| `internal/gitrepo` | reading commits and diffs without running repository programs |
| `internal/server` | `serve`: telemetry receiver, JSON API, event stream, embedded dashboard |
| `internal/usage` | rollups, price table and estimates |
| `web/` | the dashboard (React, built into `internal/server/dist`) |
| `internal/cli` | commands people run |
| `internal/golden` | golden files in tests |

## serve

It listens on 127.0.0.1 only. The dashboard and API need the token in the
printed URL, and every request must name a loopback host. The telemetry
receiver takes no token but refuses browser requests. The dashboard loads nothing
from elsewhere, which its content security policy enforces.

`POST /api/settings` is the one request that changes anything: it sets
`capture.prompts`, the prompt policy or notices. It must be JSON and from the dashboard's own origin, so that
no other page can send it with the sign-in cookie.

`GET /api/workstation` returns this machine and the hooks `install` added.

`GET /api/providers` says what each supported agent reports (`yes`, `partial` or
`no`, with a note). It is the same declaration `agentpulse providers` prints:
what an agent does not report is never filled in.

## Storage notes

SQLite runs in WAL mode with immediate write transactions, retried while another
process holds the lock. Timestamps are unix milliseconds. `abandoned` is not
stored: it is worked out when reading.
