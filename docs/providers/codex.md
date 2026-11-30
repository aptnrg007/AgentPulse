# Codex integration: observed behaviour

Recorded from one interactive session with codex-cli 0.172.0 on Linux
(2026-11-29), with hooks in a project's `.codex/hooks.json`. Anything not listed
under "Seen" is still only documentation.

## Seen

`SessionStart`, `UserPromptSubmit`, `PreModelRequest` (2), `PostModelRequest` (2),
`PreToolUse`, `PostToolUse`, `Stop`, `SessionEnd`.

- `SessionEnd` arrived about 25 minutes after the last turn, with `reason`
  `other` and no `model`.

- No payload has a timestamp: stamp on receipt.
- All carry `session_id`, `cwd`, `hook_event_name`, `model`, `transcript_path`.
  Turn events add `turn_id`. All but the model events have `permission_mode`.
- `SessionStart`: `source` (`startup` seen).
- Tool events: `tool_name` (`Bash`), `tool_input.command`, `tool_use_id`.
  `PostToolUse` adds `tool_response`, **a plain string**: no exit code, success
  flag or duration was present for the one successful call.
- Model events: `request_id` pairs them, plus `attempt_number`, `kind`
  (`sampling`), `thread_id`. `PostModelRequest` adds `status`, `error`,
  `response_id` and `token_usage`.
- `Stop`: `last_assistant_message`, `stop_hook_active`.
- `PostModelRequest` can arrive **after** the `PreToolUse` of the tool that
  response asked for.
- The hook environment had `CODEX_MANAGED_BY_NPM` and
  `CODEX_MANAGED_PACKAGE_ROOT`; neither gives the version.

## Token usage

`total_tokens = input_tokens + output_tokens` in both requests, and
`cached_input_tokens` is part of `input_tokens`. So uncached input is
`input_tokens - cached_input_tokens`. `cache_write_input_tokens` and
`reasoning_output_tokens` were 0, so whether they are also included in the input
and output counts is unconfirmed.

## Not yet seen

`PermissionRequest`, `Interrupt`, `PreCompact`, `PostCompact`, `SubagentStart`,
`SubagentStop`; a failed command; `apply_patch`; whether a hook that prints
nothing on `Stop` causes any warning. These are handled as OpenAI's schemas
describe them and declared `partial` in `agentpulse providers`.

## Installed hooks, live

**Observed** (2026-11-30, `agentpulse install`, hooks approved with `/hooks`):

- The VS Code extension (`openai.chatgpt` 26.1120.50957, client `codex_vscode`)
  runs the hooks in `~/.codex/hooks.json`: sessions, prompts, `Bash` calls, model
  requests with token usage, and `Stop`.
- A command that failed (`echo hello && false`) was recorded as completed, with
  nothing to tell it apart. What the hook's `tool_response` held was not kept.
- Opening `codex` and quitting without a prompt gave a `SessionEnd` and no
  `SessionStart`.
- Session IDs are version 7 UUIDs: sessions started within about a minute share
  their first eight characters.

## How AgentPulse records it

| Codex | AgentPulse |
| --- | --- |
| `turn_id` | `correlation.prompt_id` |
| `PostToolUse` | `tool.completed` with **no outcome**: success is not reported |
| `PreModelRequest`, `PostModelRequest` | `model.requested`, `model.completed`; left out of the timeline |
| `token_usage` | stored once per request and attempt, source `hook`; `input` excludes the cached part |
| `Interrupt` | `turn.failed`, `interrupted` |
| `apply_patch` | target is the first file; every file is checked, and added lines are scanned |

Hooks go in `$CODEX_HOME/hooks.json` (default `~/.codex/`), or
`.codex/hooks.json` with `--project`. `config.toml` is not edited. Codex runs
them only after they are approved with `/hooks`; AgentPulse never bypasses that.
The hook prints nothing. The prompt policy and notices do not apply to Codex.

Costs are estimates from OpenAI's list prices
(<https://developers.openai.com/api/docs/pricing>, read 2026-11-29), standard
tier. Its two cache-write columns, 30 minutes and 12 hours, are stored as the
table's shorter and longer write rates; Codex does not say which applies, so the
shorter is used. Reasoning tokens are assumed to be inside the output count,
which is unconfirmed.
