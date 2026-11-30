# Changelog

## 0.2.0 (not yet released)

AgentPulse now observes more than one agent: Claude Code and OpenAI Codex.

### Before you upgrade

- **Prompt text is now stored**, with secrets redacted by pattern. 0.1 did not
  store it. To store none: `agentpulse config set capture.prompts false`.
  A secret that no pattern recognises is stored as written.
- **The database is upgraded and cannot be downgraded**: 0.1 will refuse it.
  Copy `~/.agentpulse/` first if you may go back.
- Existing Claude Code hooks keep working. Replace the binary at the same path.
  Run `agentpulse install` to add Codex.

### Added

- **Codex**: sessions, prompts, tool calls, file edits, permission requests,
  subagents, compaction, findings, and token usage from its hooks. Costs are
  estimates from OpenAI's list prices. Codex runs the hooks only after you
  approve them with `/hooks`.
- `agentpulse install` and `uninstall` without a name act on every agent. The
  machine and the installed hooks are recorded.
- A prompt policy: `skip` (default), `warn` or `block` a prompt that contains a
  secret. Claude Code only.
- Optional notices inside Claude Code for high and critical findings, off by
  default. Not yet seen on a real install.
- Dashboard: Settings and Agents pages, an agent filter, usage by agent and
  model.
- `agentpulse providers` says what each agent reports. What an agent does not
  report is shown as "not reported", never as zero.
- Detection of piped passwords and word-only passwords.

### Changed

- Events are `agentpulse.event/v1`, naming the agent, model vendor, model and
  tool. Events written by 0.1 are still read.
- Sessions in which nothing happened are hidden; `sessions list --all` shows
  them.

### Known limits

- Codex does not report whether a command failed, and a denied action looks like
  an interrupted one.
- The prompt policy is a safety net, not a security control. It acts after you
  press Enter, and lets the prompt through if AgentPulse fails.
- Used on Linux (WSL2). On macOS only the automated tests have run.
- Antigravity CLI and Grok Build are not supported. Grok running Claude Code's
  hooks is ignored; that has not been confirmed with Grok itself.

## 0.1.0

Claude Code only: sessions, tool activity, token usage, cost estimates and
security findings, from the command line and a local dashboard.
