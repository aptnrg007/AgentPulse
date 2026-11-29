#!/usr/bin/env bash
# Prints (does not apply) the configuration that registers `agentpulse hook
# record` with an agent, for learning what it really sends. Recordings keep
# prompts and tool output (redacted): use a throwaway project, and remove the
# configuration afterwards.
#
# Usage: scripts/record-hooks.sh claude|codex|grok|antigravity [binary]
#
# Antigravity's PreToolUse is left out: its reply carries a permission decision,
# and no neutral reply is documented. To try one in a throwaway workspace:
#   ANTIGRAVITY_PRETOOLUSE_REPLY='{}' scripts/record-hooks.sh antigravity
set -euo pipefail

provider=${1:-}
bin=${2:-"$(dirname "$0")/../bin/agentpulse"}
if [[ ! -f $bin || ! -x $bin ]]; then
	echo "no executable at $bin (run 'make build' first)" >&2
	exit 1
fi
bin=$(cd "$(dirname "$bin")" && pwd)/$(basename "$bin")
if [[ $bin == *[\"\'\\]* || $bin == *[[:cntrl:]]* ]]; then
	echo "this binary path cannot be quoted safely: $bin" >&2
	exit 1
fi

# one handler object; $1 event, $2 reply (may be empty), $3 timeout in seconds
handler() {
	local command="'$bin' hook record $provider --event $1"
	if [[ -n $2 ]]; then command="$command --reply '${2//\"/\\\"}'"; fi
	printf '{ "type": "command", "command": "%s", "timeout": %s }' "$command" "$3"
}

# {"hooks": {Event: [ {"hooks": [handler]} ]}}, as Claude, Codex and Grok read
grouped() {
	local sep='' event timeout
	printf '{\n  "hooks": {\n'
	for event in "$@"; do
		timeout=5
		if [[ $provider == codex && ($event == SessionEnd || $event == Interrupt) ]]; then timeout=3; fi
		printf '%s    "%s": [ { "hooks": [ %s ] } ]' "$sep" "$event" "$(handler "$event" "" "$timeout")"
		sep=$',\n'
	done
	printf '\n  }\n}\n'
}

case $provider in
claude)
	grouped SessionStart SessionEnd UserPromptSubmit PreToolUse PostToolUse PostToolUseFailure \
		PermissionRequest PermissionDenied SubagentStart SubagentStop Stop StopFailure \
		PreCompact PostCompact Notification
	;;
codex)
	grouped SessionStart SessionEnd UserPromptSubmit PreToolUse PostToolUse PermissionRequest Stop \
		PreModelRequest PostModelRequest SubagentStart SubagentStop PreCompact PostCompact Interrupt
	;;
grok)
	grouped SessionStart SessionEnd UserPromptSubmit PreToolUse PostToolUse PostToolUseFailure \
		PermissionDenied Stop StopFailure StopCancelled Notification SubagentStart SubagentStop \
		PreCompact PostCompact
	;;
antigravity)
	printf '{\n  "agentpulse-record": {\n'
	for event in SessionStart PreInvocation PostInvocation Stop; do
		printf '    "%s": [ %s ],\n' "$event" "$(handler "$event" '{}' 5)"
	done
	if [[ -n ${ANTIGRAVITY_PRETOOLUSE_REPLY:-} ]]; then
		printf '    "PreToolUse": [ { "matcher": "*", "hooks": [ %s ] } ],\n' \
			"$(handler PreToolUse "$ANTIGRAVITY_PRETOOLUSE_REPLY" 5)"
	fi
	printf '    "PostToolUse": [ { "matcher": "*", "hooks": [ %s ] } ]\n  }\n}\n' "$(handler PostToolUse '{}' 5)"
	;;
*)
	echo "usage: $0 claude|codex|grok|antigravity [binary]" >&2
	exit 2
	;;
esac
