# What AgentPulse stores

Everything stays on your machine, in `~/.agentpulse/` (or `$AGENTPULSE_HOME`).
AgentPulse makes no outgoing network connections. `agentpulse serve` listens on
127.0.0.1 only.

## Stored by default

For each hook event:

- time, kind, and the session, prompt, tool call and subagent IDs
- tool name and category, and the MCP server name
- **the target**, after redaction:
  - shell tools: **the command line**, cut to 512 bytes
  - file tools: **the file path**
  - search tools: **the search pattern**
  - web fetches: the host only
  - MCP tools: `server/tool`
- outcome: success or failure, duration, and `exit code N`, `interrupted` or an
  error class
- the working directory, project root and path of Claude Code's transcript
- the git repository root and commit ID when a session starts and after each turn
- model, permission mode, Claude Code version, why a session started or ended,
  and notification type
- how many times each secret detector matched
- **the text of your prompts**, redacted and cut to 32 KB. To store none of it,
  run `agentpulse config set capture.prompts false` or use the dashboard's
  Settings page: either changes only that line of `config.toml`, backing the file
  up first. It applies from the next prompt; prompts already stored are kept.
  AgentPulse 0.1 did not store prompts by default.

The target is part of a tool's input. If your commands, paths or search patterns
are sensitive, treat the database as sensitive.

When you run `install`, AgentPulse also records **this machine's host name**,
operating system and architecture, and which hooks it added: the settings file's
path, the binary, the events, the agent's version and when. `uninstall` removes
the entry for that file. None of it leaves the machine.

## Codex

The same is stored for Codex, from its hooks: also the model, and per model
request the token counts. Its replies are not stored.

## Session diffs

The dashboard's "Show diff" runs `git` in the session's repository when you ask.
The result is redacted, leaves out files that match the sensitive file rules, and
is not stored. Redaction is pattern matching with the limits above, so a diff can
show a secret it does not recognize. External diff, textconv, hook and
filesystem monitor programs named by the repository are not run, and the working
tree is not compared if the repository configures filter programs.

## Security findings

When a rule matches, the hook stores a finding: the rule, severity, session, tool
and a line of **evidence**, which is the matching command or path after
redaction, cut to 200 characters. A finding about a secret names the detector and
where it was seen, never the secret. Text a tool writes to a file is checked as
it passes; only a matching line becomes evidence, redacted like any command, even
though file contents are otherwise not stored.

`~/.agentpulse/key` is a random per-install key used to give findings stable IDs.

## Usage from telemetry

While `agentpulse serve` runs and telemetry is enabled, it also stores, per model
request: time, session, prompt, subagent and request IDs, model, what asked for
it, token counts, Claude Code's cost estimate and duration. Per tool decision:
the tool name, accept or reject, and where the decision came from.

Claude Code's telemetry also carries your email address and account and
organization IDs. They are read and discarded, never stored. The receiver takes
no password: any program on your machine can send it data.

## Stored only if you turn it on

| Setting | Adds |
| --- | --- |
| `capture.tool_inputs = true` | the whole tool input (including file contents that are written), redacted |

## Never stored

- tool output (it is scanned for secrets and discarded)
- Claude's replies
- notification messages, permission suggestions and denial reasons
- error messages from failed tools
- tool descriptions, unless `capture.tool_inputs` is on

## Redaction, and its limits

Redaction runs in the hook process before anything is written to the database, the
spool or the logs. It recognizes:

- AWS keys, GitHub, Slack, Stripe, Google, OpenAI and Anthropic keys, JWTs and
  PEM private keys
- passwords in URLs, bearer tokens and Basic authentication headers
- passwords given to `curl -u`, `mysql -p`, `mariadb -p` and `sshpass -p`
- environment variables ending `_PASS`, `_PWD` or `PASSWORD`
- anything written as `password=…` or quoted after `password`, even a plain word
- a password `echo`ed or `printf`ed into `sudo -S`, `--password-stdin`,
  `passwd --stdin` or `chpasswd`
- `password`, `secret`, `token` or `api_key` assignments and flags with a
  random-looking value

For formats with a public prefix the first four characters are kept; for
passwords nothing is.

**It is pattern matching, and it misses things.** Each of these is currently
stored **as written**:

| Form | Example |
| --- | --- |
| A password mentioned in words | `my password is S3cretPass9` |
| A password piped another way | `cat pw.txt \| sudo -S ls`, `sudo -S ls <<< S3cretPass9` |
| A word after another name | `secret=correcthorsebattery` |
| A password that looks like a variable name | `password=correct_horse` |
| A password flag of another program | `7z a -pS3cretPass9 x.7z` |
| A secret with nothing to identify it | `git commit -m 'the code is S3cretPass9'` |

The list is not complete.

## Exports

`sessions export` and the dashboard's export link write a session's stored events
to a file of your choosing: redacted as stored, including prompts and tool inputs
if capture was on. What happens to that file is up to you.

## Files

| Path | Contents |
| --- | --- |
| `agentpulse.db` | the events (mode 0600) |
| `spool/` | events waiting because the database could not be written; redacted like the database |
| `spool/rejected.log` | spool lines that could not be stored |
| `logs/hook.log` | problems the hook met: no payloads, but errors can include IDs and paths |
| `config.toml` | your settings |
| `policy.toml` | the prompt policy, if you set one |

`install` also writes backups of your Claude settings file next to it. They
contain whatever the file contained.

## Retention and removing data

**By default, sessions are deleted 90 days after their last event.** The hook or
`serve` does this at most once a day, a little at a time, with their events,
findings and usage. Set `[retention] days` to change it, or to `0` to keep
everything. Pruned data is removed from the tables; the space and the old bytes
are reused over time, and `data vacuum` erases them at once.

| Command | Removes |
| --- | --- |
| `agentpulse sessions delete <id>` | one session |
| `agentpulse data clear` | everything recorded, the spool, the logs and `raw/`; settings, rules, prices, the key and the record of what is installed stay |
| `agentpulse data vacuum` | what has already been deleted, from the database files |

`sessions delete` and `data clear` also rebuild the database, so the deleted text
is not left in its files. If another process is using it, they say so: stop
`serve` and run `data vacuum`. Files you exported, backups of your Claude
settings, and Claude Code's own transcripts are not touched.

`agentpulse uninstall claude` stops recording.
