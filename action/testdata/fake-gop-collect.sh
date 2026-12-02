#!/usr/bin/env bash
# Test stand-in for gop (cmd/gop/actionschedule_test.go): "gop collect" copies
# STUB_GRAPH (a gop demo graph) to --out and keeps the cache state the real
# collector would: a full run first, incremental runs after it with
# --incremental, and a run.json left by a stopped run (STUB_PARTIAL set, exit
# 3) that the next run with --resume picks up. It logs each call to STUB_LOG.
# Every other command runs the real gop (REAL_GOP).
set -euo pipefail
if [ "${1:-}" != collect ]; then exec "${REAL_GOP}" "$@"; fi
shift
all="$*"
out="" stats="" cache="" inc=false resume=false
while [ $# -gt 0 ]; do
  case "$1" in
    --out) out="$2"; shift 2 ;;
    --stats-out) stats="$2"; shift 2 ;;
    --cache-dir) cache="$2"; shift 2 ;;
    --incremental) inc=true; shift ;;
    --resume) resume=true; shift ;;
    *) shift ;;
  esac
done
mode=full
if [ -n "${cache}" ] && "${inc}" && [ -f "${cache}/full-done" ]; then mode=incremental; fi
if [ -n "${cache}" ] && "${resume}" && [ -f "${cache}/run.json" ]; then mode=resume; fi
creds="token=${GITHUB_TOKEN:+set} app=${GOP_APP_ID:+set} inputs=${GOP_INPUT_TOKEN:+leaked}"
printf '%s\n' "mode=${mode} ${creds} args=${all}" >> "${STUB_LOG}"
cp "${STUB_GRAPH}" "${out}"
echo '{"endpoints":[],"total":{"endpoint":"total","sent":1}}' > "${stats}"
if [ -n "${STUB_PARTIAL:-}" ]; then
  echo '{}' > "${cache}/run.json"
  echo "gop: stopped early (max_requests): wrote a partial graph" >&2
  exit 3
fi
if [ -n "${cache}" ]; then
  rm -f "${cache}/run.json"
  touch "${cache}/full-done"
fi
