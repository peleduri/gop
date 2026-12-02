#!/usr/bin/env bash
# A stand-in for "gh api" in the Action's script tests: sends the request to
# the fake API at GOP_FAKE_GH_URL with curl and applies --jq with jq.
# Supports: gh api [-X GET] PATH [-f KEY=VALUE]... [--jq EXPR]. GET only;
# like gh, -f without -X GET would be a POST, which is rejected.
set -euo pipefail

[ "${1:-}" = "api" ] || { echo "fake gh: only 'gh api' is supported" >&2; exit 2; }
shift
method=""
path=""
jq_expr=""
params=()
while [ "$#" -gt 0 ]; do
  case "$1" in
    -X) method="$2"; shift 2 ;;
    -f) params+=(--data-urlencode "$2"); shift 2 ;;
    --jq) jq_expr="$2"; shift 2 ;;
    -*) echo "fake gh: unsupported flag $1" >&2; exit 2 ;;
    *) path="$1"; shift ;;
  esac
done
if [ -z "${method}" ]; then
  if [ "${#params[@]}" -gt 0 ]; then method="POST"; else method="GET"; fi
fi
[ "${method}" = "GET" ] || { echo "fake gh: only GET is allowed" >&2; exit 2; }

body="$(curl -fsS -G "${GOP_FAKE_GH_URL}/${path}" ${params[@]+"${params[@]}"})"
if [ -n "${jq_expr}" ]; then
  printf '%s' "${body}" | jq -r "${jq_expr}"
else
  printf '%s\n' "${body}"
fi
