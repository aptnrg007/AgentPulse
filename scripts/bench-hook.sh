#!/usr/bin/env bash
# Times sequential hook invocations and reports latency percentiles.
# Usage: scripts/bench-hook.sh [runs] [response-kilobytes]
# With a second argument the response is padded to that size.
set -euo pipefail
cd "$(dirname "$0")/.."
runs=${1:-1000}
pad_kb=${2:-0}

make -s build >/dev/null
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export AGENTPULSE_HOME=$work/home

# The largest PostToolUse fixture's payload, with an ID we can vary.
fixture=$(ls -S internal/provider/claude/testdata/[0-9]*/PostToolUse/*.json | grep -v golden | head -n 1 || true)
python3 -I - "$fixture" "$pad_kb" >"$work/payload.json" <<'PY'
import json, sys
payload = json.load(open(sys.argv[1]))["payload"]
payload["tool_use_id"] = "BENCH_ID"
if int(sys.argv[2]):
    line = "func main() { fmt.Println(token, password) }\n"
    payload["tool_response"] = {"content": line * (int(sys.argv[2]) * 1024 // len(line))}
print(json.dumps(payload))
PY
payload=$(<"$work/payload.json")

for ((i = 0; i < runs; i++)); do
	printf '%s' "${payload/BENCH_ID/toolu_bench_$i}" >"$work/in.json"
	start=${EPOCHREALTIME/./}
	bin/agentpulse hook claude <"$work/in.json"
	end=${EPOCHREALTIME/./}
	echo $((end - start))
done >"$work/us.txt"

echo "fixture $fixture, $(wc -c <"$work/payload.json") bytes, $runs runs"
sort -n "$work/us.txt" | awk '{ v[NR] = $1 / 1000 }
	function pct(p) { i = int(NR * p / 100 + 0.999999); return v[i < 1 ? 1 : i] }
	END { printf "p50 %.1f ms  p95 %.1f ms  p99 %.1f ms  max %.1f ms\n", pct(50), pct(95), pct(99), v[NR] }'

# Anything not stored directly shows up here and makes the numbers misleading.
problems=$(grep -c . "$AGENTPULSE_HOME/logs/hook.log" || true)
echo "hook log lines: $problems"
