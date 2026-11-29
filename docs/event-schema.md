# Event envelope v1

Every event AgentPulse stores is one envelope, **the same shape for every
agent**: `provider` says which agent, `model` which vendor and model, `tool`
which tool. The Go types are in
`internal/event`, and the formal definition is `internal/event/schema.json`
(JSON Schema 2020-12).

```json
{
  "spec": "agentpulse.event/v1",
  "id": "evt_…",
  "time": "2026-11-28T10:30:25.412Z",
  "provider": { "name": "claude_code", "version": "2.1.332" },
  "session_id": "claude_code:<provider session id>",
  "project": { "id": "prj_…", "root": "/abs/path" },
  "kind": "tool.completed",
  "event_name": "PostToolUse",
  "model": { "vendor": "anthropic", "name": "claude-opus-5-5" },
  "correlation": { "prompt_id": "…", "tool_use_id": "…", "agent_id": null, "agent_type": null },
  "tool": { "name": "Bash", "category": "shell", "target": "go test ./...", "mcp_server": null },
  "outcome": { "status": "ok", "duration_ms": 2840, "error": null },
  "privacy": { "content_captured": false, "redactions": 0, "detector_hits": [] },
  "provider_data": { "hook_event_name": "PostToolUse", "permission_mode": "default" }
}
```

(`model` is shown for illustration: Claude Code reports it only when a session
starts.)

## Versions

v1 only adds to v0, which AgentPulse 0.1 wrote: `event_name`, `model`, `usage`,
`correlation.request_id` and the two `model.*` kinds. Both are accepted, so
events already stored or spooled stay valid. A v0 event has the model only in
`provider_data.model`.

## Fields

| Field | Notes |
| --- | --- |
| `id` | See below |
| `provider` | The agent, not the model's maker |
| `event_name` | What the agent calls the event |
| `model` | Absent unless the event reports one. `vendor` is worked out from the name (`anthropic`, `openai`, `google`, `xai`) and absent when it is not recognised |
| `usage` | Only on `model.completed`: `input`, `output`, `cache_read`, `cache_write`, `reasoning`, `total`. `input` excludes cached input. A count that is not reported is absent, never zero |
| `correlation.request_id` | Pairs `model.requested` with `model.completed`; otherwise absent |
| `time` | UTC. Hooks carry no timestamp, so it is the time of receipt |
| `provider.version` | `null` when unknown |
| `project` | `null` until the writer resolves it from the working directory |
| `correlation` | Each member is `null` when it does not apply |
| `tool` | `null` for events that are not about a tool |
| `tool.target` | Redacted. Path, command, search pattern, URL host or `server/tool` |
| `outcome` | `null` unless something finished |
| `outcome.error` | A short class (`exit code 1`, `interrupted`), never tool output |
| `privacy.detector_hits` | Rule IDs and counts, never the matched text |
| `content` | Absent unless content capture is enabled: `prompt`, `tool_input` |
| `findings` | Absent unless a security rule matched: `fingerprint`, `rule`, `category`, `severity`, `source`, redacted `evidence` |
| `provider_data` | Provider-specific values: `hook_event_name`, and where present `permission_mode`, `cwd`, `transcript_path`, `model`, `source`, `reason`, `trigger`, `phase`, `notification_type`, `injected`, `truncated`, `git_root`, `git_head`, `policy_action` (`blocked` or `warned`) |

## Kinds

`session.started`, `session.ended`, `prompt.submitted`, `tool.started`,
`tool.completed`, `tool.failed`, `permission.requested`, `permission.denied`,
`permission.decided` (from telemetry: `provider_data.decision` and
`decision_source`),
`agent.started`, `agent.stopped`, `turn.completed`, `turn.failed`,
`context.compacted`, `notification`, `provider.unknown`, `model.requested`,
`model.completed` (no agent records these yet: Claude Code reports model
requests only as telemetry).

## Tool categories

`shell`, `file.read`, `file.write`, `search`, `web`, `agent`, `mcp`, `task`,
`other`.

## IDs

IDs are `evt_` followed by 26 lowercase characters.

- **Events with a natural key** (a `tool_use_id`, or the `prompt_id` of a prompt
  the user typed): the first 26 characters of
  `base32(sha256(provider|session|kind|key))`, where `session` is the provider's
  own session ID. Ingesting the same event twice stores it once.
- **Everything else:** a ULID. Its time part is the receipt time. Its random part
  is a hash of the raw payload, so the adapter stays a pure function. Two
  byte-identical payloads received in the same millisecond share an ID.

A project ID is `prj_` followed by the first 16 characters of
`base32(sha256(root))`.
