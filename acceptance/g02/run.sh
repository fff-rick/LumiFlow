#!/usr/bin/env bash
set -euo pipefail
repo_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
cd "$repo_dir"
docker compose -f acceptance/g02/compose.yaml up -d --wait --wait-timeout 120
export G02_MYSQL_TEST_DSN="root@tcp(127.0.0.1:${G02_MYSQL_PORT:-13362})/fluxfeed_g02?parseTime=true&charset=utf8mb4&interpolateParams=true"
export G02_REDIS_TEST_ADDR="127.0.0.1:${G02_REDIS_PORT:-16382}"
export G02_KAFKA_TEST_ADDR="127.0.0.1:${G02_KAFKA_PORT:-19094}"
cd FluxFeed/apps/api
go test -buildvcs=false -race ./internal/application/interaction ./internal/infra/cache ./internal/interfaces/http/router \
  -run 'TestActionCommitBeforeCache|TestGetStatsIgnoresLegacyCountersOnJSONMiss|TestInvalidateVideoStatClearsL1EvenWhenRedisFails|TestG02DurabilityIntegration|TestG02ActionRepositoryIntegration' -v -count=1
