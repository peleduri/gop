#!/usr/bin/env bash
# The gop Action's report step: renders the report in the format the
# report-format input names.
#
#   GOP_OUT             output directory holding graph.json
#   GOP_REPORT_FORMAT   html (report.html, the default), md (report.md),
#                       json (report.json, gop.findings/v1) or none
#   GOP_BASELINE_DIR    optional: the previous run's artifact. html and md
#                       open with what changed since its graph.json; json
#                       marks findings new, recurring or closed against its
#                       report.json (or its graph.json)
#   GOP_BIN             gop binary (default gop; tests point it elsewhere)
#
# A baseline gop cannot compare (another enterprise or schema) still gives
# the full report, without the comparison.
set -euo pipefail

gop="${GOP_BIN:-gop}"
out="${GOP_OUT:?GOP_OUT is required}"
format="${GOP_REPORT_FORMAT:-html}"
case "${format}" in
  none)
    echo "gop action: report-format none: no report rendered"
    exit 0
    ;;
  html | md | json) ;;
  *)
    echo "gop action: report-format must be html, md, json or none, got \"${format}\""
    exit 1
    ;;
esac

file="${out}/report.${format}"
prev=""
if [ -n "${GOP_BASELINE_DIR:-}" ]; then
  if [ "${format}" = json ] && [ -f "${GOP_BASELINE_DIR}/report.json" ]; then
    prev="${GOP_BASELINE_DIR}/report.json"
  elif [ -f "${GOP_BASELINE_DIR}/graph.json" ]; then
    prev="${GOP_BASELINE_DIR}/graph.json"
  fi
fi
if [ -n "${prev}" ]; then
  if "${gop}" report --graph "${out}/graph.json" --format "${format}" --previous "${prev}" --out "${file}"; then
    exit 0
  fi
  echo "gop action: cannot compare with the baseline; writing the report without the comparison"
fi
"${gop}" report --graph "${out}/graph.json" --format "${format}" --out "${file}"
