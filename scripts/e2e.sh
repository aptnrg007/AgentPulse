#!/usr/bin/env bash
# End-to-end check against the real Claude Code CLI. It needs a logged-in
# `claude` and uses your account: 1 run to check recording, then 2 x E2E_RUNS to
# measure what the hooks cost. It is never part of `make test`.
#
#   E2E_RUNS=5     timed runs with and without hooks (0 skips timing)
#   E2E_MODEL=     model for claude, e.g. haiku (default: your default)
#
# Everything is written under a temporary directory, except the transcripts
# Claude Code keeps for any session.
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
runs=${E2E_RUNS:-5}
command -v claude >/dev/null || { echo "claude is not on PATH" >&2; exit 1; }

make -C "$repo" -s build >/dev/null
bin=$repo/bin/agentpulse
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export AGENTPULSE_HOME=$work/agentpulse
# If this runs inside a Claude Code session, do not look like part of it.
unset CLAUDECODE CLAUDE_CODE_SESSION_ID CLAUDE_CODE_CHILD_SESSION CLAUDE_CODE_ENTRYPOINT \
	CLAUDE_CODE_EXECPATH CLAUDE_CODE_SSE_PORT CLAUDE_CODE_MESSAGING_SOCKET \
	CLAUDE_CODE_MESSAGING_TOKEN AI_AGENT

mkdir -p "$work/project/.claude"
cd "$work/project"
git init -q
printf 'module e2e\n\ngo 1.22\n' >go.mod
printf 'package main\n\nimport "fmt"\n\nfunc main() {\n\tfmt.Println("hello")\n}\n' >main.go
cp main.go "$work/main.go.orig"
settings=.claude/settings.local.json
printf '{\n  "permissions": {\n    "allow": []\n  }\n}\n' >"$settings"
cp "$settings" "$work/settings.orig"

prompt='Read main.go, add a comment, then run go vet'
run_claude() {
	cp "$work/main.go.orig" main.go
	timeout 300 claude -p "$prompt" --permission-mode acceptEdits \
		--allowedTools "Read,Edit,Bash(go vet:*)" ${E2E_MODEL:+--model "$E2E_MODEL"} </dev/null
}

fail() {
	echo "FAIL: $*" >&2
	echo "--- hook log" >&2
	cat "$AGENTPULSE_HOME/logs/hook.log" >&2 2>/dev/null || true
	exit 1
}

echo "== recording ($(claude --version))"
"$bin" install claude --project
run_claude >"$work/claude.out" || fail "claude exited with an error: $(cat "$work/claude.out")"
"$bin" events list --json --limit 0 >"$work/events.json"
python3 -I - "$work/events.json" <<'PY' || fail "recorded events are not as expected"
import collections, json, sys
events = json.load(open(sys.argv[1]))
kinds = collections.Counter(e["kind"] for e in events)
print("recorded:", dict(sorted(kinds.items())))
missing = [k for k in ("session.started", "prompt.submitted", "turn.completed") if not kinds[k]]
ids = lambda kind: {e["correlation"]["tool_use_id"] for e in events if e["kind"] == kind}
if not ids("tool.started") & ids("tool.completed"):
    missing.append("a tool.started and tool.completed pair with one tool_use_id")
if not any(e["kind"] == "tool.completed" and e["tool"]["category"] == "file.write" for e in events):
    missing.append("a completed file.write")
if missing:
    sys.exit("missing: " + ", ".join(missing))
PY
[[ ! -s $AGENTPULSE_HOME/logs/hook.log ]] || fail "the hook logged problems"
session=$("$bin" sessions list --json | python3 -I -c 'import json,sys; print(json.load(sys.stdin)[0]["id"])')
"$bin" sessions show "$session"

if ((runs > 0)); then
	echo "== timing: $runs runs with hooks and $runs without, alternating"
	timed() {
		local start=${EPOCHREALTIME/./}
		run_claude >"$work/claude.out" || fail "claude exited with an error"
		echo $(((${EPOCHREALTIME/./} - start) / 1000)) >>"$1"
	}
	for ((i = 1; i <= runs; i++)); do
		timed "$work/with.ms"
		"$bin" uninstall claude --project >/dev/null
		timed "$work/without.ms"
		"$bin" install claude --project >/dev/null
	done
	python3 -I - "$work/with.ms" "$work/without.ms" <<'PY'
import statistics, sys
with_, without = ([int(x) for x in open(p)] for p in sys.argv[1:])
a, b = statistics.median(with_), statistics.median(without)
print("with hooks   ", with_, "median", a, "ms")
print("without hooks", without, "median", b, "ms")
print("median difference", a - b, "ms")
PY
fi

"$bin" uninstall claude --project >/dev/null
cmp "$settings" "$work/settings.orig" || fail "uninstall did not restore the settings file"
echo "PASS: settings restored"
