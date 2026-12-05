#!/usr/bin/env bash
set -euo pipefail
repo_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
cd "$repo_dir"
report_root="$repo_dir/acceptance/g11/reports"
mkdir -p "$report_root"
report_dir=$(mktemp -d "$report_root/run-XXXXXXXX")
echo "Regression logs: $report_dir"
# Fixed project name owns only disposable G11 resources; never load the private .env.
compose=(docker compose --env-file /dev/null -p lumiflow-g11-ci -f acceptance/g02/compose.yaml)
cleanup() {
  status=$?
  trap - EXIT
  "${compose[@]}" ps -a > "$report_dir/compose-ps.txt" 2>&1 || status=1
  "${compose[@]}" logs --no-color > "$report_dir/dependencies.log" 2>&1 || status=1
  "${compose[@]}" down --volumes --remove-orphans > "$report_dir/cleanup.log" 2>&1 || status=1
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
export G02_MYSQL_PORT=${G02_MYSQL_PORT:-13365}
export G02_REDIS_PORT=${G02_REDIS_PORT:-16385}
export G02_KAFKA_PORT=${G02_KAFKA_PORT:-19096}
export G02_MYSQL_TEST_DSN="root@tcp(127.0.0.1:$G02_MYSQL_PORT)/fluxfeed_g02?parseTime=true&charset=utf8mb4&interpolateParams=true"
export G02_REDIS_TEST_ADDR="127.0.0.1:$G02_REDIS_PORT"
export G02_KAFKA_TEST_ADDR="127.0.0.1:$G02_KAFKA_PORT"
export P6_MYSQL_TEST_DSN="root@tcp(127.0.0.1:$G02_MYSQL_PORT)/?parseTime=true&charset=utf8mb4"
export P6_KAFKA_TEST_BROKERS="127.0.0.1:$G02_KAFKA_PORT"
git rev-parse HEAD > "$report_dir/source-sha.txt"
"${compose[@]}" up -d --wait --wait-timeout 180 2>&1 | tee "$report_dir/startup.log"
status=0
(
  cd FluxFeed/apps/api
  go test -buildvcs=false -race -json -timeout=5m -count=1 \
    ./internal/application/interaction ./internal/infra/cache ./internal/interfaces/http/router \
    -run '^(TestActionCommitBeforeCache|TestGetStatsIgnoresLegacyCountersOnJSONMiss|TestInvalidateVideoStatClearsL1EvenWhenRedisFails|TestG02DurabilityIntegration|TestG02ActionRepositoryIntegration)$'
) > "$report_dir/g02.jsonl" 2> "$report_dir/g02.stderr.log" || status=1
python3 scripts/ci/verify_go_tests.py "$report_dir/g02.jsonl" 1 \
  FluxFeed/internal/application/interaction:TestActionCommitBeforeCache \
  FluxFeed/internal/infra/cache:TestGetStatsIgnoresLegacyCountersOnJSONMiss \
  FluxFeed/internal/infra/cache:TestInvalidateVideoStatClearsL1EvenWhenRedisFails \
  FluxFeed/internal/interfaces/http/router:TestG02DurabilityIntegration \
  FluxFeed/internal/interfaces/http/router:TestG02DurabilityIntegration/like \
  FluxFeed/internal/interfaces/http/router:TestG02DurabilityIntegration/favorite \
  FluxFeed/internal/interfaces/http/router:TestG02DurabilityIntegration/transaction_rollback \
  FluxFeed/internal/interfaces/http/router:TestG02DurabilityIntegration/Kafka_unavailable \
  FluxFeed/internal/interfaces/http/router:TestG02DurabilityIntegration/Redis_unavailable \
  FluxFeed/internal/interfaces/http/router:TestG02DurabilityIntegration/Redis_and_Kafka_unavailable \
  FluxFeed/internal/interfaces/http/router:TestG02ActionRepositoryIntegration \
  FluxFeed/internal/interfaces/http/router:TestG02ActionRepositoryIntegration/cold_cross-video_inserts \
  FluxFeed/internal/interfaces/http/router:TestG02ActionRepositoryIntegration/bound_parameters_survive_SQL_quoting \
  FluxFeed/internal/interfaces/http/router:TestG02ActionRepositoryIntegration/noop_avoids_stat_write_lock_and_permits_shared_video_guard \
  FluxFeed/internal/interfaces/http/router:TestG02ActionRepositoryIntegration/visibility_writer_waits_for_interaction_commit \
  FluxFeed/internal/interfaces/http/router:TestG02ActionRepositoryIntegration/retry_emits_postcommit_effects_once \
  FluxFeed/internal/interfaces/http/router:TestG02ActionRepositoryIntegration/notification_duplicate_preserves_existing_content_and_read_state \
  FluxFeed/internal/interfaces/http/router:TestG02ActionRepositoryIntegration/retry_rollback_and_success \
  FluxFeed/internal/interfaces/http/router:TestG02ActionRepositoryIntegration/retry_exhausted \
  FluxFeed/internal/interfaces/http/router:TestG02ActionRepositoryIntegration/cancel_retry_wait \
  FluxFeed/internal/interfaces/http/router:TestG02ActionRepositoryIntegration/deadline_during_failed_transaction \
  FluxFeed/internal/interfaces/http/router:TestG02ActionRepositoryIntegration/lock_timeout_is_not_retried \
  FluxFeed/internal/interfaces/http/router:TestG02ActionRepositoryIntegration/ambiguous_network_failure_is_not_retried \
  2>&1 | tee "$report_dir/g02-verification.txt" || status=1
(
  cd live-platform
  go test -buildvcs=false -race -json -timeout=90s -count=3 \
    ./internal/queryprojection ./internal/stats ./internal/mq
) > "$report_dir/p6.jsonl" 2> "$report_dir/p6.stderr.log" || status=1
python3 scripts/ci/verify_go_tests.py "$report_dir/p6.jsonl" 3 \
  github.com/example/live-platform/internal/queryprojection:TestQueryProjectionsWithRealMySQL \
  github.com/example/live-platform/internal/mq:TestConsumerReadinessWithRealIdleKafka \
  github.com/example/live-platform/internal/stats:TestAggregatorRetriesProjectionFailureWithoutLosingDelta \
  2>&1 | tee "$report_dir/p6-verification.txt" || status=1
exit "$status"
