#!/usr/bin/env bash
# Prints (does not apply) the settings JSON that registers the M0 payload recorder.
# Usage: scripts/register-recorder.sh [path-to-agentpulse-binary]
set -euo pipefail

bin=${1:-"$(dirname "$0")/../bin/agentpulse"}
if [[ ! -f $bin || ! -x $bin ]]; then
	echo "no executable at $bin (run 'make build' first)" >&2
	exit 1
fi
bin=$(realpath "$bin")
if [[ $bin == *[\"\\]* || $bin == *[[:cntrl:]]* ]]; then
	echo "binary path cannot be written into JSON as is: $bin" >&2
	exit 1
fi

# "name:matcher"; UserPromptSubmit and Stop do not support matchers.
events=(
	SessionStart:'*' SessionEnd:'*' UserPromptSubmit: PreToolUse:'*' PostToolUse:'*'
	PostToolUseFailure:'*' PermissionRequest:'*' PermissionDenied:'*' SubagentStart:'*'
	SubagentStop:'*' Stop: StopFailure:'*' PreCompact:'*' PostCompact:'*' Notification:'*'
)

printf '{\n  "hooks": {\n'
sep=''
for event in "${events[@]}"; do
	name=${event%%:*}
	matcher=${event#*:}
	printf '%s    "%s": [\n      {\n' "$sep" "$name"
	if [[ -n $matcher ]]; then
		printf '        "matcher": "%s",\n' "$matcher"
	fi
	printf '        "hooks": [\n          { "type": "command", "command": "%s", "args": ["hook", "record"], "timeout": 5 }\n        ]\n      }\n    ]' "$bin"
	sep=$',\n'
done
printf '\n  }\n}\n'
