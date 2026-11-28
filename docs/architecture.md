# Architecture

```
Claude Code ──hook (JSON on stdin)──▶ agentpulse hook claude ──▶ SQLite ◀── agentpulse CLI
                                            │ database fails          ▲
                                            ▼ or deadline near        │
                                       spool/*.jsonl ──── replay ─────┘
```

Claude Code starts one short-lived `agentpulse hook claude` per event. It is the
only writer. There is no daemon.

## The hook

1. Read stdin, up to `max_stdin_bytes`.
2. `provider/claude.Normalize`: payload to a v0 envelope
   ([event-schema.md](event-schema.md)). Pure.
3. `privacy.Apply`: redact, drop content that is not captured, scan and discard
   tool output. Nothing is written before this step, and the store rejects an
   envelope that skipped it.
4. `store.Ingest`: one transaction for the project, session, event and counters.
5. If time remains, replay one spool file.

It always exits 0 and writes nothing to stdout. It has `deadline_ms` in total and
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
| `internal/provider/claude` | payload adapter, settings install and uninstall, fixtures |
| `internal/store` | SQLite, migrations, queries, spool |
| `internal/hook` | the hot path |
| `internal/cli` | commands people run |
| `internal/golden` | golden files in tests |

## Storage notes

SQLite runs in WAL mode with immediate write transactions, retried while another
process holds the lock. Timestamps are unix milliseconds. `abandoned` is not
stored: it is worked out when reading.
