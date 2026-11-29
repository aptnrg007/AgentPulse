# Codex integration: observed behaviour

Recorded from one interactive session with codex-cli 0.172.0 on Linux
(2026-11-29), with hooks in a project's `.codex/hooks.json`. Anything not listed
under "Seen" is still only documentation.

## Seen

`SessionStart`, `UserPromptSubmit`, `PreModelRequest` (2), `PostModelRequest` (2),
`PreToolUse`, `PostToolUse`, `Stop`.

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

`SessionEnd`, `PermissionRequest`, `Interrupt`, `PreCompact`, `PostCompact`,
`SubagentStart`, `SubagentStop`; a failed command; `apply_patch`; whether a hook
that prints nothing on `Stop` causes any warning.
