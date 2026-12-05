#!/usr/bin/env bash
set -euo pipefail
repo_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
cd "$repo_dir"
# A runner cancellation can kill the regression shell before its EXIT trap runs.
report_dir="$repo_dir/acceptance/g11/reports/fallback"
mkdir -p "$report_dir"
compose=(docker compose --env-file /dev/null -p lumiflow-g11-ci -f acceptance/g02/compose.yaml)
status=0
"${compose[@]}" ps -a > "$report_dir/compose-ps.txt" 2>&1 || status=1
"${compose[@]}" logs --no-color > "$report_dir/dependencies.log" 2>&1 || status=1
"${compose[@]}" down --volumes --remove-orphans > "$report_dir/cleanup.log" 2>&1 || status=1
exit "$status"
