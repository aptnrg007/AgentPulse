# Security of AgentPulse

What it protects, what it does not, and what it assumes. For what is stored, see
[privacy.md](privacy.md).

## It observes; it does not protect

AgentPulse never blocks or changes what Claude Code does. Findings are pattern
matches made as events arrive: they can be wrong in both directions, and a command
written to avoid them will avoid them.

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
