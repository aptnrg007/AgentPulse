# Security of AgentPulse

What it protects, what it does not, and what it assumes. For what is stored, see
[privacy.md](privacy.md).

## It observes; it is not protection

By default AgentPulse never blocks or changes what Claude Code does. Findings are
pattern matches made as events arrive: they can be wrong in both directions, and a
command written to avoid them will avoid them.

## The prompt policy

`agentpulse policy set prompts warn|block`, or the dashboard's Settings page, makes the hook warn about, or reject, a
submitted prompt in which a secret detector matches. It is a safety net against
accidents, **not a security control**:

- it acts after you press Enter, before the model processes the prompt
- a secret no pattern recognises goes through
- if AgentPulse fails, is missing or runs out of time, the prompt goes through
- anyone who can edit your settings can remove the hooks or the policy
- **do not count on a blocked prompt staying off your disk.** AgentPulse stores
  it redacted (unless prompt capture is off). Claude Code's documentation says its
  own transcript and prompt history can still contain it as typed, though in one
  test with 2.1.332 neither did
- tool calls are never blocked
- only Claude Code can be blocked so far. Grok Build running Claude's hooks is
  ignored, so nothing of it is blocked either

Blocking and warning have each been seen to work once, with Claude Code 2.1.332
on Linux.

## Notices

`agentpulse policy set notices on` (off by default) makes the hook show a message
inside the agent when a tool call about to run, or a submitted prompt, has a high
or critical finding. It names the rules that matched. It makes no decision: the
call and the permission prompts go on as they would have. Findings that appear
only in a tool's output are not announced.

## Redaction

Secrets are removed before anything is written, by pattern. Forms it misses are
listed in [privacy.md](privacy.md). Treat `~/.agentpulse/` as sensitive: it holds
the text of your prompts (unless `capture.prompts = false`), command lines and
file paths. A secret that no pattern recognises is stored as written.

## Local access

- Files are created readable by you only.
- `serve` listens on 127.0.0.1. The dashboard and API need the random token in
  the URL it prints, and only accept a loopback host name, which stops a web page
  from reaching them through DNS rebinding.
- **The telemetry receiver has no password.** Any process on the machine,
  including another user's, can send it false usage data. It cannot read anything
  back.
- Other users of the machine can connect to both ports. Run `serve` only on
  machines where that is acceptable.
- AgentPulse makes no outgoing connections.

## What it runs

- `git`, in a session's repository: `rev-parse` from the hook, and `diff` when you
  press "Show diff". External diff, textconv, hook and filesystem monitor programs
  that a repository configures are not run, and a working tree with filter
  programs is not compared.
- Nothing taken from a recorded command is ever executed.

## Your settings

`install` and `uninstall` change only AgentPulse's own entries, after backing the
file up. They refuse a file that is not valid JSON.
