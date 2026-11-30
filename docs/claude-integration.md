# Claude Code integration: observed behaviour

Observed with Claude Code 2.1.332 on Linux (WSL2): five sessions, covering
`auto` and `default` permission modes. "Observed" means seen in a recording;
anything taken from the documentation or inferred says so.

Fixtures are in `internal/provider/claude/testdata/`. They hold four of the five
sessions. The fifth added no new payload shape and was left out:

```sh
go run ./scripts/anonymize -skip 43783f0a
```

## Hook events

All 15 events were registered in user settings. Every payload had `session_id`,
`hook_event_name`, `cwd`, `transcript_path` and `scratchpad_dir`. No payload had
a timestamp.

| Event | Fixtures | Other fields always present | Sometimes present |
| --- | --- | --- | --- |
| SessionStart | 3 | `source` (`startup`, `clear`) | `model` (absent after `/clear`) |
| SessionEnd | 3 | `reason` (`prompt_input_exit`, `clear`), `prompt_id` | |
| UserPromptSubmit | 9 | `prompt`, `prompt_id`, `permission_mode` | |
| PreToolUse | 16 | `tool_name`, `tool_input`, `tool_use_id`, `prompt_id`, `permission_mode`, `effort` | `agent_id`, `agent_type` (in subagents) |
| PermissionRequest | 2 | `tool_name`, `tool_input`, `permission_suggestions`, `prompt_id`, `permission_mode`, `effort`. **No `tool_use_id`** | |
| PostToolUse | 14 | as PreToolUse, plus `tool_response`, `duration_ms` | `agent_id`, `agent_type` |
| PostToolUseFailure | 2 | as PreToolUse, plus `error` (string), `is_interrupt`, `duration_ms` | |
| SubagentStart | 1 | `agent_id`, `agent_type`, `prompt_id` | |
| SubagentStop | 6 | `agent_id`, `agent_type` (may be empty), `agent_transcript_path`, `background_tasks`, `session_crons`, `stop_hook_active`, `prompt_id`, `permission_mode`, `effort` | `last_assistant_message` |
| Stop | 8 | `last_assistant_message`, `background_tasks`, `session_crons`, `stop_hook_active`, `prompt_id`, `permission_mode`, `effort` | |
| Notification | 2 | `message`, `notification_type` (`idle_prompt`), `prompt_id` | |

**Not observed, so there are no fixtures:** PermissionDenied, StopFailure,
PreCompact, PostCompact.

The payload's `effort` is an object (`{"level": "medium"}`). The recorder found a
Claude Code version in the hook process environment (2.1.332).

## Tool shapes

| Tool | `tool_input` | `tool_response` |
| --- | --- | --- |
| Bash | `command`, `description` | `stdout`, `stderr`, `interrupted`, `isImage`, `noOutputExpected` (no exit code) |
| Read | `file_path` | `type`, `file{filePath, content, numLines, startLine, totalLines}` |
| Write | `file_path`, `content` | `type`, `filePath`, `content`, `structuredPatch`, `originalFile` (null for a new file), `userModified` |
| Edit | `file_path`, `old_string`, `new_string`, `replace_all` | `filePath`, `oldString`, `newString`, `originalFile`, `structuredPatch`, `userModified`, `replaceAll` |
| Agent | `description`, `prompt`, `subagent_type` | `isAsync`, `status`, `agentId`, `description`, `resolvedModel`, `prompt`, `outputFile`, `canReadOutputFile`, `canContinueAgent` |
| SubagentHandback | `message` | `success`, `message` |
| Grep | no such tool | |

No Grep tool appeared. Asked to use it, Claude replied that it had none, and
searches ran as Bash `grep`. This rests on Claude's own report and on the tool
list of one other 2.1.332 session.

A failing Bash command fires PostToolUseFailure with no `tool_response`; `error`
starts with `Exit code N`.

## Behaviour that affects the M1 design

1. **UserPromptSubmit also fires for prompts the user did not type.** When the
   subagent handed back, it fired with a prompt starting
   `<agent-message from="<agent_id>">` and the **same `prompt_id`** as the real
   prompt. PLAN.md derives the `prompt.submitted` event ID from `prompt_id`, so
   the two would collide.
2. **Agents can run asynchronously.** The Agent tool's PostToolUse arrived after
   9 ms with `status: async_launched`. The subagent then ran for about 5 s,
   interleaved with main-thread tool calls under the same `prompt_id`.
3. **SubagentStop often fires without SubagentStart.** 7 of the 8 recorded had
   an empty `agent_type`, no start, and arrived after Stop. Each coincided with a
   `prompt_suggestion` API request; that they belong to it is an inference.
4. **`cwd` changes within a session.** It was the launch directory at first and a
   subdirectory after a Bash `cd`. `transcript_path` stayed under the launch
   directory.
5. **SessionEnd carried a `prompt_id`** with no UserPromptSubmit hook: telemetry
   shows it belongs to `/exit`.
6. **A manual denial fires no hook** (documented, not observed). PreToolUse and
   PermissionRequest run before the dialog. PermissionDenied is only for auto
   mode denials, and PostToolUseFailure does not run for denials. A denied call
   therefore looks like a `tool.started` that never finishes.
7. **A session can start being recorded mid-way.** A running session picked up
   newly added hooks, so its first event was UserPromptSubmit, with no
   SessionStart.
8. **SessionEnd is not guaranteed.** The session begun by `/clear` has none in
   the recordings. The cause is unknown; the hooks may have been removed first.
9. **`/clear`** ends the session (`reason: clear`) and starts a new
   `session_id` with `source: clear` and no pointer to the old one.

## OpenTelemetry

- Events arrive as log records. The name is in the `event.name` attribute (and
  the body as `claude_code.<name>`); the record's `event_name` field is empty.
- Numbers are not typed consistently: `api_request` has integer `duration_ms`,
  `tool_result` has a string.
- Metrics use delta temporality.
- `api_request` has `request_id`, `session.id`, `prompt.id`, `model`,
  `input_tokens`, `output_tokens`, `cache_read_tokens`,
  `cache_creation_tokens`, `cost_usd`, `query_source`, and `agent_id` in
  subagents. `query_source` values seen: `repl_main_thread`,
  `agent:builtin:Explore`, `generate_session_title`, `prompt_suggestion`.
- `tool_decision` has `tool_use_id`, `decision`, `source`. `source` was
  `config` for automatic accepts and `user_temporary` after a dialog was
  approved. A `reject` decision has not been observed.
- A session already running when the `env` block was added sent no telemetry.
- Across 12 `api_request` events, the four token totals equalled the
  `claude_code.token.usage` metric exactly, and cost agreed to rounding.
- Every record carries `user.email`, `user.id`, `user.account_id`,
  `user.account_uuid` and `organization.id`. The M2 receiver must not store them
  by accident.
- Prompt and response text were `<REDACTED>` with the settings used.

## Questions

1. **Does OTel `session.id` equal the hook `session_id`?** Yes.
2. **Does user-scope `env` enable telemetry?** Yes, with the `env` block in
   `~/.claude/settings.json`, for sessions started afterwards.
3. **Does `api_request` carry `prompt.id`, `model` and all four token counts?**
   Yes.
4. **`tool_response` shapes?** See above. There is no Grep tool to record.
5. **Can PermissionRequest be correlated with `tool_use_id`?** Not directly: it
   has none. The matching PreToolUse arrived 16 to 31 ms earlier with the same
   `prompt_id`, `tool_name` and `tool_input`. Identical parallel calls would be
   ambiguous.
6. **Does PreToolUse fire for a tool the user then denies?** Yes, by ordering
   and by the documentation. It fired before PermissionRequest, so before any
   decision. Both recorded prompts were approved, so a denial has not been
   observed.
7. **Do running sessions pick up hook changes without a restart?** Hooks: yes.
   Telemetry `env`: no.

## Gaps

| Gap | Affects |
| --- | --- |
| PreCompact and PostCompact payloads | M1.3 has no fixture for `context.compacted` |
| A manual denial | Behaviour 6 and question 6 rest on documentation |
| PermissionDenied | No fixture for `permission.denied` |
| StopFailure | No fixture for `turn.failed`; needs an API error |

## M0 recordings were not redacted

The M0 recorder and `scripts/otlp-dump` wrote unredacted data to
`$AGENTPULSE_HOME/raw/` (mode 0600), because redaction did not exist yet. The
recorder was removed in M1.6; `hook claude` redacts before every write. Delete
`raw/` once it is no longer needed. Recording new fixtures means restoring the
recorder from git history (commit `85ef341`).

## PLAN.md edits (applied after M0 review)

1. Treat a UserPromptSubmit whose prompt starts with `<agent-message ` as
   injected: do not count it as a prompt, and give it a ULID. Check other
   injected wrappers when observed.
2. Time subagents from SubagentStart to SubagentStop, never from the Agent
   tool's `duration_ms`. The timeline indents by `agent_id`, not by order.
3. Ignore a SubagentStop with an empty `agent_type` in agent counts and in the
   timeline.
4. M2: read the event name from `event.name` and accept numbers as strings.
5. Delete `hook record` once M1.6 replaces it.
6. `permission.denied` covers auto mode denials only. Show a `tool.started` with
   no completion as "no result", not as an error. Manual denials come from
   `tool_decision` in M2, once a `reject` has been observed.
7. Link `permission.requested` to a tool call by `prompt_id`, `tool_name` and
   `target`.
8. M1.5 and M1.8: handle sessions with no start, no end or no model.
9. M2.3: say that running sessions need a restart before usage is collected.

## M1 measurements

**Hook latency** (`scripts/bench-hook.sh`, WSL2, ext4, 16 threads, default
config, one process per event, no concurrency). Target: p99 under 50 ms.

| Payload | Runs | p50 | p95 | p99 | max |
| --- | --- | --- | --- | --- | --- |
| Largest PostToolUse fixture (1.6 KB) | 1000 | 9.0 ms | 9.8 ms | 10.9 ms | 16.8 ms |
| Same with a 256 KB response | 300 | 13.7 ms | 16.6 ms | 20.9 ms | 24.5 ms |

**Payloads over `max_stdin_bytes`.** Claude Code writes `tool_use_id` after
`tool_response`, so cutting a large payload would lose the ID. The hook keeps the
complete leading fields, takes `tool_use_id` and `duration_ms` from the end, and
marks the event `provider_data.truncated`.

**Read-only database.** Opening one leaves `-wal` and `-shm` files that are also
read-only, and they stay so after the database's permissions are restored. Every
later write then fails. `store.Open` makes them writable again when the database
is.

## M1 end-to-end run

`make e2e` (`E2E_MODEL=haiku`), Claude Code 2.1.332, headless `claude -p`,
2026-11-28. Passed: session.started, prompt.submitted, 3 tool.started and
tool.completed pairs including an Edit, turn.completed and session.ended were
recorded, the hook log was empty, and uninstall restored the settings file byte
for byte.

**Wall time, same prompt, runs alternating:**

| | Runs (ms) | Median |
| --- | --- | --- |
| With hooks | 7841, 7971, 8165, 8346, 8807 | 8165 ms |
| Without hooks | 7629, 7931, 7784, 7582, 7573 | 7629 ms |

**Median difference: 536 ms** (7%). The hook process itself takes about 10 ms
(see above), and the recording run had 12 events, so it explains roughly 120 ms.
The rest is **unexplained**: it may be Claude Code's own cost of running hooks,
or noise from five runs whose time is mostly API latency. Not investigated.

Also observed in headless mode:

- A Bash command outside `--allowedTools` fired PreToolUse and PermissionRequest
  and was refused. **No PostToolUse, PostToolUseFailure or PermissionDenied
  followed.** This is the first observation of a refusal that fires nothing; it
  is not the same as a person denying a dialog.
- `session.ended` had `reason: other`.
- No model was recorded for the session. Whether SessionStart omits it in headless
  mode has not been checked.

## M2 telemetry check

One headless run (`claude -p --model haiku --settings <file>`), Claude Code
2.1.332, with the `env` block written by `install --usage`, against
`agentpulse serve`:

- The logs-specific variables work; the generic endpoint variable is not needed.
- `--settings` loads both hooks and `env`.
- 5 `api_request` events were stored. Their totals equalled Claude Code's own
  report for the run (`--output-format json`) exactly: 10 input, 1,008 output,
  101,262 cache read and 14,263 cache write tokens, and $0.00437022.
- `query_source` was `sdk` in headless mode.
- This compares with the headless report, not with `/cost` in an interactive
  session.

Documented, not tested: Claude Code ignores the telemetry exporter variables in a
repository's `.claude/settings.json` and `settings.local.json`.

A second headless run, with a foreground Explore subagent, compared
`/api/usage` with Claude Code's report: all four token totals differed by 0.00%
(8 input, 1,211 output, 45,044 cache read, 29,814 cache write over 4 requests),
and both cost estimates equalled the reported $0.00583094. Haiku only; the
session again had no model in the sessions table.

**Interactive `/cost` (M2 acceptance).** A new interactive session on
2026-11-28, `serve` running, settings installed with `install --usage`. Run by
the user; stored rows compared with the pasted `/cost` output.

| | `/cost` | Stored |
| --- | --- | --- |
| Sonnet input / output | 518 / 254 | 518 / 254 |
| Sonnet cache read / write | 167.8k / 14.8k | 167,802 / 14,843 |
| Sonnet cost | $0.0797 | $0.0797282 |
| Haiku input / output / cost | 1.2k / 13 / $0.0001 | 1,163 / 13 / $0.0001228 |
| Total cost | $0.0799 | $0.0798510 |

Equal to the precision `/cost` prints, so within the 1% required. The pricing
table gave the same $0.0798510. Telemetry included the `generate_session_title`
and `prompt_suggestion` requests as well as 4 main-thread ones. One short session
without subagents.

Also from this setup: a session resumed after install picked up both the hooks
and the telemetry settings, and had no model in the sessions table although
telemetry reported one.

## M3 measurements

With security rules in the hook, `scripts/bench-hook.sh` over 1000 runs: p50
10.3 ms, p95 11.5 ms, **p99 13.0 ms** (11.6 ms before M3's rules).

## M3 live check

One headless Haiku session (Claude Code 2.1.332, default capture settings) in a
temporary repository: it read a planted `.env`, ran
`git push --force origin main` against a local bare remote, and wrote the same
strings to a fixture file.

- Findings: `cmd.git_force_push_main` (high), `file.env` (medium),
  `secret.exposed` (high) and `secret.assignment` (medium) from the Read; the
  command and both secrets again at **info** from the Write.
- Neither planted secret appeared in any file under `AGENTPULSE_HOME`; the hook
  log was empty.
- `security scan` afterwards added nothing.
- Claude's own reply repeated both secrets. AgentPulse does not store replies,
  but Claude Code's transcript holds them.

## M4 measurements

Recording the commit runs `git rev-parse` in SessionStart and Stop hooks only,
bounded by 60 ms. Over 300 runs each in this repository (small, on ext4): Stop
p50 12.5 ms, p99 15.4 ms; PostToolUse p50 10.1 ms, p99 12.1 ms. A large repository
or one on a slow filesystem has not been measured; if git exceeds the bound, the
event is recorded without a commit.

With the search index (migration 0005): p99 12.8 ms over 1000 runs, and 21.0 ms
with a 256 KB response, much the same as before it.

## M4 live check

One headless Haiku session (Claude Code 2.1.332) in a temporary repository. The
start and end commits were recorded; the dashboard API showed the committed
change and the uncommitted one separately, and listed the untracked file by name.
Claude combined `git add`, `git commit` and `git push --force origin main` into
one command, and the force push inside it was found, with outcome `ran`. The
planted token appeared in no file under the data directory.

## M5: CI measurements

GitHub-hosted shared runners, 2026-11-28 (`make perf`).

| Runner | Hook p50 / p99 (500 runs) | Scan of 256 KB |
| --- | --- | --- |
| ubuntu-latest | 5.4 / 6.3 ms | 6.2 ms |
| macos-latest | 12.1 / 19.5 ms | 6.6 ms |

The hook meets its 50 ms target on both. The scan is over its 5 ms target on
both runners (about 4 ms on the development machine); CI fails only above 20 ms.

On macOS only the automated tests have run. AgentPulse has not been used with
Claude Code there. A file size limit does not stop an append on that runner, so
the simulated full disk test is skipped on macOS.

## Other agents that run Claude's hooks

**Documented by xAI, not yet observed.** Grok Build runs the hooks in
`~/.claude/settings.json` by default. `hook claude` records nothing when
`GROK_HOOK_EVENT` is set or the payload has `hookEventName`. P0 must confirm both
on a real Grok session. v0.1.0 has no such check, so with it installed Grok
sessions may appear as Claude Code's.

## Prompt policy replies

For `UserPromptSubmit` the hook prints
`{"decision":"block","reason":…,"hookSpecificOutput":{"hookEventName":"UserPromptSubmit","suppressOriginalPrompt":true}}`
or `{"systemMessage":…}`.

**Block, observed** in one interactive session, Claude Code 2.1.332, Linux
(2026-11-29), with a fake password:

- The prompt was rejected. The transcript has a `system` entry "UserPromptSubmit
  operation blocked by hook:" followed by the reason, and no `Original prompt:`.
- The blocked prompt was in no file under `~/.claude`, the transcript and
  prompt history included, searched just after the session. The documentation
  says they can contain it, so do not rely on this.
- The next prompt was answered normally and had a new `prompt_id`.

**Warn, observed** in a second session the same day: the prompt was sent and
answered; the user confirmed the warning; the transcript holds it as a
`hook_system_message` attachment, and it appeared in none of the transcript's
`api-request` entries, so the model was not given it.

Not tested: other Claude Code versions, macOS, headless mode, and whether other
events show a `systemMessage`.

## Notices

The hook prints `{"systemMessage":…}` for `PreToolUse` and `UserPromptSubmit`.
**Not yet observed for `PreToolUse`:** that the message is shown, and that the
permission prompt appears exactly as without it. `UserPromptSubmit` is the same
reply as the prompt policy's warning, seen above.

## VS Code extension

**Observed** (2026-11-30, extension 2.1.332 in a WSL window, hooks from
`~/.claude/settings.json` as written by `install`):

- Sessions, prompts, `Bash` calls with durations, a failed call
  (`exit code 1`) and `Stop` were recorded. The transcript names the client
  `claude-vscode`.
- With `serve` running, telemetry delivered token usage, cost and tool
  decisions. Before it was running, none arrived.
- A session with only a start and an end, under a second long, appeared around
  a window reload. That the reload caused it is an inference.

Not tested: file edits, permission prompts answered by hand, subagents.
