#!/usr/bin/env bash
set -euo pipefail
repo_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
cd "$repo_dir"
command -v k6 >/dev/null
run_id="$(date -u +%Y%m%dT%H%M%SZ)-$$"
report_dir="$repo_dir/acceptance/g02/reports/$run_id"
mkdir -p "$report_dir"
docker compose -f acceptance/g02/compose.yaml up -d --wait --wait-timeout 120
export G02_MYSQL_TEST_DSN="root@tcp(127.0.0.1:${G02_MYSQL_PORT:-13362})/fluxfeed_g02?parseTime=true&charset=utf8mb4&interpolateParams=true"
export G02_REDIS_TEST_ADDR="127.0.0.1:${G02_REDIS_PORT:-16382}"
export G02_KAFKA_TEST_ADDR="127.0.0.1:${G02_KAFKA_PORT:-19094}"
export G02_K6=1 G02_K6_REPORT_DIR="$report_dir" G02_K6_RUN_ID="$run_id"
cd FluxFeed/apps/api
failures=0
for mode in ${G02_LOAD_MODES:-hot spread}; do
  [[ "$mode" == hot || "$mode" == spread ]] || { echo "invalid mode: $mode" >&2; exit 1; }
  for vus in ${G02_LOAD_LEVELS:-2 10 30}; do
    [[ "$vus" =~ ^[1-9][0-9]*$ ]] || { echo "invalid VU level: $vus" >&2; exit 1; }
    if ! G02_K6_MODE="$mode" G02_K6_VUS="$vus" go test -buildvcs=false ./internal/interfaces/http/router \
      -run '^TestG02K6LoadIntegration$' -v -count=1 -timeout 20m \
      2>&1 | tee "$report_dir/$mode-${vus}vu.log"; then
      failures=$((failures + 1))
    fi
  done
done
printf 'G02 reports: %s\n' "$report_dir"

if (( failures > 0 )); then
  printf 'G02 failed profiles: %d; inspect reports above\n' "$failures" >&2
  exit 1
fi
