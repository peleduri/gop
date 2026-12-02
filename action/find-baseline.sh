#!/usr/bin/env bash
# find-baseline.sh
#
# The baseline lookup of the gop Action's reach gate (fail-on-reach-increase).
# Picks the newest previous successful run of this workflow that ran on the
# default branch of this repository and still has an unexpired artifact named
# GOP_BASELINE_NAME, and writes found=true and run-id=<id> (or found=false) to
# GITHUB_OUTPUT.
#
# Only runs started by push, schedule or workflow_dispatch whose head
# repository is GITHUB_REPOSITORY itself count. The API's branch filter
# matches a run's head branch name, so a pull_request run from a fork whose
# branch is named like the default branch also matches it; such a run can
# change the workflow it runs with and must never become the baseline.
#
# Reads GITHUB_REPOSITORY, GITHUB_RUN_ID, GITHUB_OUTPUT, GOP_BASELINE_NAME and
# GH_TOKEN (through gh, needs "actions: read"). Only GET requests.
set -euo pipefail

repo="${GITHUB_REPOSITORY}"
name="${GOP_BASELINE_NAME}"

if ! workflow_id="$(gh api "repos/${repo}/actions/runs/${GITHUB_RUN_ID}" --jq .workflow_id)"; then
  echo "gop action: cannot read this workflow run; fail-on-reach-increase needs 'actions: read' in the workflow permissions"
  exit 1
fi
# Strip any CR so the same parsing works in Git Bash on Windows.
workflow_id="${workflow_id%$'\r'}"
branch="$(gh api "repos/${repo}" --jq .default_branch)"
branch="${branch%$'\r'}"

# One line per run: id, event, head repository, head branch, separated by
# the ASCII unit separator (not whitespace, so an empty field stays empty).
# The comparisons happen in bash, so no repository or branch name is ever
# spliced into a jq program.
runs="$(gh api -X GET "repos/${repo}/actions/workflows/${workflow_id}/runs" \
  -f status=success -f branch="${branch}" -f per_page=30 \
  --jq '.workflow_runs[] | [(.id | tostring), (.event // ""), (.head_repository.full_name // ""), (.head_branch // "")] | join("\u001f")' | tr -d '\r')"

lower() { printf '%s' "$1" | tr '[:upper:]' '[:lower:]'; }
want_repo="$(lower "${repo}")"

run_id=""
while IFS=$'\x1f' read -r id event head_repo head_branch; do
  [ -n "${id}" ] || continue
  if [ "${id}" = "${GITHUB_RUN_ID}" ]; then continue; fi
  case "${event}" in
    push | schedule | workflow_dispatch) ;;
    *) continue ;;
  esac
  if [ "$(lower "${head_repo}")" != "${want_repo}" ]; then continue; fi
  if [ "${head_branch}" != "${branch}" ]; then continue; fi
  n="$(gh api -X GET "repos/${repo}/actions/runs/${id}/artifacts" -f name="${name}" \
    --jq '[.artifacts[] | select(.expired | not)] | length')"
  n="${n%$'\r'}"
  if [ "${n}" -gt 0 ]; then run_id="${id}"; break; fi
done <<< "${runs}"

if [ -z "${run_id}" ]; then
  echo "gop action: no baseline, skipping"
  echo "found=false" >> "${GITHUB_OUTPUT}"
  exit 0
fi
echo "gop action: baseline from run ${run_id}"
{ echo "found=true"; echo "run-id=${run_id}"; } >> "${GITHUB_OUTPUT}"
