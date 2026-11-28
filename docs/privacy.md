# What AgentPulse stores

Everything stays on your machine, in `~/.agentpulse/` (or `$AGENTPULSE_HOME`).
AgentPulse makes no network connections.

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
- model, permission mode, Claude Code version, why a session started or ended,
  and notification type
- how many times each secret detector matched

The target is part of a tool's input. If your commands, paths or search patterns
are sensitive, treat the database as sensitive.

## Stored only if you turn it on

| Setting | Adds |
| --- | --- |
| `capture.prompts = true` | prompt text, redacted |
| `capture.tool_inputs = true` | the whole tool input (including file contents that are written), redacted |

## Never stored

- tool output (it is scanned for secrets and discarded)
- Claude's replies
- notification messages, permission suggestions and denial reasons
- error messages from failed tools
- tool descriptions, unless `capture.tool_inputs` is on

## Redaction, and its limits

Redaction runs in the hook process before anything is written to the database, the
spool or the logs. It recognizes AWS keys, GitHub, Slack, Stripe, Google,
OpenAI and Anthropic keys, JWTs, PEM private keys, passwords in URLs, bearer
tokens, and `password`, `secret`, `token` or `api_key` assignments and flags with
a random-looking value. For formats with a public prefix the first four
characters are kept; for passwords nothing is.

**It is pattern matching, and it misses things.** Each of these is currently
stored **as written**:

| Form | Example |
| --- | --- |
| `curl -u` | `curl -u admin:S3cretPass9 https://x` |
| Basic authentication header | `Authorization: Basic YWRtaW46…` |
| `mysql -p`, `sshpass -p` | `mysql -uroot -pS3cretPass9` |
| Names such as `DB_PASS` | `export DB_PASS=S3cretPass9` |
| A password piped in | `echo "S3cretPass9" \| docker login --password-stdin` |
| A password made of words, or under 8 characters | `password=correcthorsebattery` |
| A secret with nothing to identify it | `git commit -m 'the code is S3cretPass9'` |

The list is not complete.

## Files

| Path | Contents |
| --- | --- |
| `agentpulse.db` | the events (mode 0600) |
| `spool/` | events waiting because the database could not be written; redacted like the database |
| `spool/rejected.log` | spool lines that could not be stored |
| `logs/hook.log` | problems the hook met: no payloads, but errors can include IDs and paths |
| `config.toml` | your settings |

`install` also writes backups of your Claude settings file next to it. They
contain whatever the file contained.

## Removing data

`agentpulse uninstall claude` stops recording. There is no command to delete data
yet: remove `~/.agentpulse/`.
