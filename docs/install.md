# Installing AgentPulse

Linux and macOS, amd64 and arm64. Windows is not supported.

AgentPulse has been used with Claude Code 2.1.332 on Linux. On macOS the automated
tests pass, but it has not yet been used with Claude Code there.
AgentPulse is tested with Claude Code 2.1.332. `agentpulse doctor` warns when
yours is newer.

## From a release

Download the archive for your system and `checksums.txt` from the
[releases page](https://github.com/aptnrg007/AgentPulse/releases), then:

```sh
sha256sum --check --ignore-missing checksums.txt   # macOS: shasum -a 256 -c checksums.txt --ignore-missing
tar -xzf agentpulse_*.tar.gz agentpulse
mkdir -p ~/.local/bin && mv agentpulse ~/.local/bin/
```

The binaries are not signed. If macOS refuses to run one you downloaded with a
browser, and the checksum matched:

```sh
xattr -d com.apple.quarantine ~/.local/bin/agentpulse
```

## From source

Needs Go (see `go.mod`) and Node.js with npm.

```sh
git clone https://github.com/aptnrg007/AgentPulse && cd AgentPulse
make build        # writes bin/agentpulse
```

`go install` is not enough on its own: it builds without the dashboard.

## Set up

Put the binary where it will stay, keep its name `agentpulse`, and:

```sh
agentpulse install --dry-run   # see the changes to your settings
agentpulse install             # every supported agent found, with usage export
agentpulse doctor
```

Claude Code and Codex are supported. **Codex runs new hooks only after you
approve them**: start `codex` and run `/hooks`. Codex reports token usage through
its hooks, so nothing else needs setting up there; see
[providers/codex.md](providers/codex.md). `--no-usage` leaves Claude Code's usage
export off. If
your settings already send telemetry somewhere else, only the hooks are added.
`agentpulse install claude` does one agent, without usage unless you add
`--usage`.

Restart running Claude Code sessions to send usage. Usage is received only while
`agentpulse serve` runs. Read [privacy.md](privacy.md) before you start.

## Upgrade

Replace the binary at the same path. The database is upgraded the next time it is
opened, and **cannot be downgraded**: an older version will refuse it. To keep the
option of going back, copy `~/.agentpulse/` first.

After upgrading, run `agentpulse install claude` again, or `agentpulse status`:
either upgrades the database. A hook has too little time for a long upgrade and
would keep spooling.

## Uninstall

```sh
agentpulse uninstall                  # removes only AgentPulse's hooks and settings
rm ~/.local/bin/agentpulse
```

Your data stays in `~/.agentpulse/` (or `$AGENTPULSE_HOME`) until you delete it.
`agentpulse install` also left backups of your Claude settings next to them,
named `*.agentpulse-bak.*`.
