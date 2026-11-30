#!/usr/bin/env bash
# bench-xl.sh: the extra-large scale baseline. Generates the synthetic xl
# enterprise (gop demo --size xl), then prints:
#   - collect: requests by endpoint and simulated hours at 3,500 requests an
#     hour, from a full Collect against the scaled fake GitHub API (GOP_SCALE=xl)
#   - gop report (html, md): wall time, peak RSS and output size
#   - gop summary, gop what-if and MCP startup (initialize + tools/list) time
# Synthetic data only; nothing talks to GitHub.
#
# Usage: scripts/bench-xl.sh [--size xl|large|medium] [--seed N] [--skip-collect]
set -euo pipefail

size=xl
seed=1
collect=1
while [ $# -gt 0 ]; do
  case "$1" in
    --size) size="$2"; shift 2 ;;
    --seed) seed="$2"; shift 2 ;;
    --skip-collect) collect=0; shift ;;
    -h|--help) sed -n '2,11p' "$0"; exit 0 ;;
    *) echo "bench-xl: unknown argument $1" >&2; exit 2 ;;
  esac
done

root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
gop="$work/gop"
(cd "$root" && go build -o "$gop" ./cmd/gop)

# measure LABEL CMD...: wall seconds and peak RSS of one command.
if /usr/bin/time -l true >/dev/null 2>&1; then
  timeflag=-l # macOS: max RSS in bytes
else
  timeflag=-v # GNU time: max RSS in KB
fi
measure() {
  local label="$1"; shift
  local start end rss
  start=$(date +%s.%N 2>/dev/null || date +%s)
  /usr/bin/time "$timeflag" "$@" >"$work/out.txt" 2>"$work/time.txt" || {
    echo "$label: failed"; tail -5 "$work/time.txt"; return 1; }
  end=$(date +%s.%N 2>/dev/null || date +%s)
  if [ "$timeflag" = -l ]; then
    rss=$(awk '/maximum resident set size/ {printf "%.0f", $1/1048576}' "$work/time.txt")
  else
    rss=$(awk -F: '/Maximum resident set size/ {printf "%.0f", $2/1024}' "$work/time.txt")
  fi
  printf '%-28s %8.2fs  peak RSS %6s MB' "$label" "$(echo "$end - $start" | bc)" "$rss"
}

graph="$work/graph.json"
echo "== gop demo --size $size --seed $seed"
measure "demo" "$gop" demo --size "$size" --seed "$seed" --out "$graph"
printf '  graph %s MB\n' "$(du -m "$graph" | cut -f1)"

echo "== report"
for fmt in html md; do
  out="$work/report.$fmt"
  measure "report --format $fmt" "$gop" report --graph "$graph" --format "$fmt" --out "$out"
  printf '  output %s KB\n' "$(du -k "$out" | cut -f1)"
done

echo "== other commands"
measure "summary" "$gop" summary --graph "$graph" --out "$work/summary.json"; echo
measure "what-if --pin deploy@main" "$gop" what-if --graph "$graph" --pin action:acme-actions/deploy@main --reduce-owners 5; echo
init='{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"bench","version":"0"}}}'
list='{"jsonrpc":"2.0","id":2,"method":"tools/list"}'
printf '%s\n%s\n' "$init" "$list" >"$work/mcp.in"
measure "MCP startup (serve)" sh -c "\"$gop\" serve --graph \"$graph\" <\"$work/mcp.in\""; echo

if [ "$collect" = 1 ]; then
  echo "== collect against the scaled fake GitHub API (GOP_SCALE=$size)"
  (cd "$root" && GOP_SCALE="$size" go test ./internal/collect -run '^TestScaleCollect$' -count=1 -v) |
    sed -n '/scale [0-9]* orgs/,/^--- /p' | sed '$d' | sed 's/^        //'
fi
