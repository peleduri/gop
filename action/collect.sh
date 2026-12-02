#!/usr/bin/env bash
# The gop Action's collect step: runs gop collect with the Action's inputs.
#
# Inputs come from the environment (action.yml sets them):
#   GOP_ENTERPRISE, GOP_OUT                     enterprise slug, output directory
#   GOP_INPUT_TOKEN, GOP_INPUT_APP_ID,
#   GOP_INPUT_APP_KEY                           credentials (masked, then passed to gop collect only)
#   GOP_CACHE_DIR                               on-disk response cache ("" = off); --resume is always on with it
#   GOP_INCREMENTAL, GOP_FULL_EVERY             "true" and days, with GOP_CACHE_DIR
#   GOP_PARALLEL, GOP_MAX_REQUESTS, GOP_RESERVE numbers; "" or 0 leaves gop's default
#   GOP_BIN                                     gop binary (default gop; tests point it elsewhere)
#
# Writes graph.json and stats.json (requests per endpoint family) to
# GOP_OUT. A run that stops early (gop collect exit 3: --max-requests,
# --reserve, the rate limit or a cancel) is not a failure here: the partial
# graph is kept for the upload, "partial=true" goes to GITHUB_OUTPUT, the step
# summary gets one line, and the next run with the same cache resumes. Any
# other gop error fails the step. Nothing printed names a node.
set -euo pipefail

gop="${GOP_BIN:-gop}"
out="${GOP_OUT:?GOP_OUT is required}"
ent="${GOP_ENTERPRISE:?GOP_ENTERPRISE is required}"

# Mask every line of every credential before anything else runs. A
# multi-line value must be masked line by line: ::add-mask:: takes one line.
while IFS= read -r line; do
  line="${line%$'\r'}"
  if [ -n "${line}" ]; then echo "::add-mask::${line}"; fi
done <<< "${GOP_INPUT_APP_KEY:-}"
if [ -n "${GOP_INPUT_TOKEN:-}" ]; then echo "::add-mask::${GOP_INPUT_TOKEN}"; fi
# Keep the credentials out of the environment of every other command: each
# one is passed to gop collect alone.
app_id="${GOP_INPUT_APP_ID:-}"
app_key="${GOP_INPUT_APP_KEY:-}"
token="${GOP_INPUT_TOKEN:-}"
unset GOP_INPUT_APP_ID GOP_INPUT_APP_KEY GOP_INPUT_TOKEN

fail() { echo "gop action: $*"; exit 1; }

# number NAME VALUE: VALUE must be empty or a non-negative integer.
number() {
  case "$2" in
    "" ) ;;
    *[!0-9]* ) fail "$1 must be a whole number, got \"$2\"" ;;
  esac
}
number parallel "${GOP_PARALLEL:-}"
number max-requests "${GOP_MAX_REQUESTS:-}"
number reserve "${GOP_RESERVE:-}"
number full-every "${GOP_FULL_EVERY:-}"

mode=""
if [ -n "${app_id}" ] && [ -n "${app_key}" ]; then
  mode=app
  if [ -n "${token}" ]; then echo "gop action: app-id and app-private-key are set; using GitHub App mode, the token input is ignored"; fi
elif [ -n "${app_id}" ] || [ -n "${app_key}" ]; then
  fail "App mode needs both app-id and app-private-key"
elif [ -n "${token}" ]; then
  mode=token
else
  fail "set app-id and app-private-key (recommended), or token"
fi

mkdir -p "${out}"
args=(collect --enterprise "${ent}" --out "${out}/graph.json" --stats-out "${out}/stats.json")

cache="${GOP_CACHE_DIR:-}"
if [ -n "${cache}" ]; then
  mkdir -p "${cache}"
  # gop refuses a cache other users can read (it holds API responses), and a
  # restored cache keeps the runner's default mode.
  chmod 700 "${cache}"
  if [ -f "${cache}/run.json" ]; then
    echo "gop action: the previous run stopped early; resuming it from the cache"
  fi
  # --resume reuses what an interrupted run fetched and is a no-op after a
  # complete run, so it is always on with a cache.
  args+=(--cache-dir "${cache}" --resume)
fi
case "${GOP_INCREMENTAL:-false}" in
  true)
    [ -n "${cache}" ] || fail "incremental needs cache-dir"
    args+=(--incremental)
    if [ -n "${GOP_FULL_EVERY:-}" ]; then args+=(--full-every "${GOP_FULL_EVERY}"); fi
    ;;
  false | "") ;;
  *) fail "incremental must be \"true\" or \"false\", got \"${GOP_INCREMENTAL}\"" ;;
esac
if [ -n "${GOP_PARALLEL:-}" ] && [ "${GOP_PARALLEL}" != 0 ]; then
  if [ "${mode}" = app ]; then
    args+=(--parallel "${GOP_PARALLEL}")
  else
    echo "gop action: parallel applies to GitHub App mode only; one token reads the orgs one after another"
  fi
fi
if [ -n "${GOP_MAX_REQUESTS:-}" ] && [ "${GOP_MAX_REQUESTS}" != 0 ]; then args+=(--max-requests "${GOP_MAX_REQUESTS}"); fi
if [ -n "${GOP_RESERVE:-}" ] && [ "${GOP_RESERVE}" != 0 ]; then args+=(--reserve "${GOP_RESERVE}"); fi

set +e
if [ "${mode}" = app ]; then
  GOP_APP_ID="${app_id}" GOP_APP_PRIVATE_KEY="${app_key}" "${gop}" "${args[@]}"
else
  GITHUB_TOKEN="${token}" "${gop}" "${args[@]}"
fi
rc=$?
set -e
unset app_id app_key token

partial=false
case "${rc}" in
  0) ;;
  3)
    partial=true
    echo "::warning::gop collect stopped early and wrote a partial graph; the next run with the same cache resumes it"
    if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
      echo "gop: partial graph (collection stopped early); the next run with the same cache resumes it" >> "${GITHUB_STEP_SUMMARY}"
    fi
    ;;
  *) exit "${rc}" ;;
esac
if [ -n "${GITHUB_OUTPUT:-}" ]; then echo "partial=${partial}" >> "${GITHUB_OUTPUT}"; fi
