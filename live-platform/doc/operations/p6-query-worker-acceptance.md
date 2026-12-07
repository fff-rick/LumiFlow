# P6 Query / Worker 本地验收与切换

本轮基于 `main@7254b96`，将保留的 Query / Worker 改动独立交付。范围为单机融合 Compose；生产切流、多 Broker 故障和 HA 容量不在本轮验收结论内。

## 改动和故障原因

- Gateway 的房间列表、详情、消息历史和统计读取进入 Query；控制面写入、媒体及播放接口仍进入 Room。
- Query 使用只读账号读取自己的用户、房间、消息及统计实体投影；运行进程不连接 Redis，也不联查其他业务 schema。
- `020_query_room_stats_projections.sql` 创建并首次回填房间、统计投影。房间事件按聚合版本更新，统计按快照时间更新，重复和旧事件不会累计计数。
- Stats Worker 将快照发布到 `live.stats.v1`，Query 消费组持久化快照。发布失败保留增量供下轮重试；进程启动时为活跃房间补发一次快照。
- `/health` 只表示进程存活；`/ready` 检查角色使用的实际依赖、消费组分配和已分配分区积压。Compose 使用 `/ready` 健康检查。
- 融合 Compose 的 FluxFeed Worker 等待 API 健康后启动，避免两者同时初始化 RBAC 权限表导致启动事务死锁。多副本部署仍需另行验证启动并发。

此前消费者组虽然是 Stable，空分区没有业务记录，`PollRecords` 就不会返回用于初始化水位的分区记录，因此所有消费者一直报告水位未知，Worker 持续 503。现在探针直接查询 Broker 的起止 offset，并结合消费进度/已提交 offset 判断积压；查询超时、权限错误、消费错误或分配期间变更均拒绝就绪。刷新 Broker 水位也避免旧缓存把新增积压误判为零。消费者取消后释放 rebalance 屏障，防止关闭连接卡住。

`KAFKA_CONSUMER_MAX_READY_LAG` 默认 1000，按每个消费者已分配分区的积压总数判断；0 表示必须追平。探针总超时 800ms，单 Broker 开发环境通过并不代表跨机房部署具有相同探针延迟。

## 自动回归

普通测试不要求外部依赖；真实依赖测试需显式设置环境变量。以下命令只启动独立验收资源，不复用融合环境的数据卷。

根级 CI 已通过 [G11 回归脚本](../../../scripts/ci/regression.sh)自动执行本节三个包的三轮 race 测试，并核对真实 MySQL、真实 Kafka 及统计失败重试用例各通过三次，缺失或跳过均失败。复验、原始日志和专用资源清理见 [G11 验收包](../../../acceptance/g11/README.md)。

```bash
# 仓库根目录；端口可改，但测试环境变量必须同步修改。
G02_MYSQL_PORT=13364 G02_REDIS_PORT=16384 G02_KAFKA_PORT=19095 \
  docker compose -p lumiflow-p6-test -f acceptance/g02/compose.yaml up -d --wait

cd live-platform
go test -buildvcs=false -race ./...
go vet -buildvcs=false ./...
P6_MYSQL_TEST_DSN='root@tcp(127.0.0.1:13364)/?parseTime=true&charset=utf8mb4' \
P6_KAFKA_TEST_BROKERS=127.0.0.1:19095 \
  go test -buildvcs=false -race -timeout=90s \
  ./internal/queryprojection ./internal/stats ./internal/mq -count=3
```

MySQL 测试创建并删除自己的 `lumiflow_p6_test_*` 数据库，使用真实迁移中的表定义验证房间版本去重、用户昵称联接、统计乱序和重复、状态筛选及不存在的记录。Kafka 测试创建独立 topic/group，验证无需先发送消息即可就绪、阻塞处理时超过积压门槛、消费完成后恢复，以及取消和关闭均能退出。Stats 测试覆盖发布失败后重试，不丢失增量。

结束后在仓库根目录清理专用资源：

```bash
G02_MYSQL_PORT=13364 G02_REDIS_PORT=16384 G02_KAFKA_PORT=19095 \
  docker compose -p lumiflow-p6-test -f acceptance/g02/compose.yaml down --volumes
```

## 融合 Compose 切换

所有命令从仓库根目录运行，凭据仅由根目录 `.env` 提供。先备份数据库，保留数据卷与 Kafka 消费位点。

```bash
compose() {
  docker compose --env-file .env --project-directory live-platform -p lumiflow \
    -f live-platform/docker-compose.yml -f live-platform/docker-compose.integration.yml "$@"
}
compose config --quiet
compose build
```

1. 若旧环境仍运行 G02 之前的异步写入版本，先按 [G02 切换步骤](../../../acceptance/g02/README.md#上线切换先排空旧动作再开放同步写) 暂停旧 API 写入，保留旧 Worker 排空 `fluxfeed.interaction`；连续核对消费位点、DLQ 和 SQL 计数。空 topic 的 offset 可以尚未提交，但必须确认各分区起止 offset 均为 0。禁止在新同步写入开放后回放旧动作。
2. 部署迁移、Stats topic/DLQ、Worker、Query 和 Gateway。迁移来自镜像内 `/app/migrations`；不得改写已执行迁移文件或删除迁移账本。
3. G02 首次切换保留旧 Redis 行为/v1 键，仅让新 `video:stat:v2:*` 从 SQL 重建；已有 v2 时用 SCAN + UNLINK 定向失效。禁止 FLUSHDB。重启全部 FluxFeed API 清除 L1，再请求 Feed 核对持久化状态。
4. Worker 就绪后验证房间写入经 Outbox/Kafka 出现在 Query，并抽查房间列表、详情和统计。事件读模型有传播延迟，写响应的成功不等于 Query 已立即可见。

```bash
compose up -d --no-build
compose exec -T live-worker wget -qO- http://127.0.0.1:9090/ready
compose exec -T live-query wget -qO- http://127.0.0.1:8084/api/v1/rooms
make health
```

## Query 重建和回退

快照重建工具使用源 schema 的读取账号及 Query 写入账号，在线 Query 继续仅持有 Query 只读账号。可重复执行，房间较旧快照不会覆盖较新事件。

```bash
QUERY_PROJECTION_REBUILD_BATCH_SIZE=1 compose run --rm --no-deps \
  -e QUERY_PROJECTION_REBUILD_BATCH_SIZE=1 live-query-projection-rebuild
```

该命令重建用户、房间及历史消息，**不重建在线人数统计**。统计需要保留的 `live.stats.v1` 快照事件：恢复时暂停 Query projector，记录其原位点，仅将 Query group 回放到所需位置，再等待追平；活跃房间也可通过重启 Stats Worker 补发当前快照。必须保留 Redis 和 `room_like_snapshots` 的备份；超过 Kafka 保留期的非活跃房间历史统计不保证可完整恢复。不得重置 `fluxfeed-counter` 等其他业务消费组。

回退时先切回与旧读路径兼容的 Gateway / Query 镜像，再停新 Stats 发布者；保留新增表、topic 和消费位点。G02 同步事务写入必须保留，不能用回退 Query / Worker 的名义重新启用旧异步成功语义。

## 本轮实测记录

自动测试：live-platform 全量 race、FluxFeed 全量测试及 G02 真实故障回归通过；P6 MySQL/Kafka 回归连续三轮通过。Go vet、模块依赖检查、Compose 配置和 Kubernetes 静态规则通过。未安装 kustomize，未执行集群渲染和部署。

融合 Compose 实测（2026-12-02）：

| 场景 | 结果 |
| --- | --- |
| G02 切换前核对 | 旧互动 topic 的 6 个分区起止 offset 均为 0，两次采样一致；互动 DLQ 不存在；SQL 计数差异为 0 |
| 新写路径启用 | 全部 FluxFeed API / Worker 已换新镜像；v2 展示缓存原有键为 0，保留旧键并通过 Feed 回源 |
| 空闲 Worker | 无需先注入业务事件，`/ready` 返回 200，Compose 健康状态为 healthy |
| 真实业务投影 | BFF 登录、SRS 推流、Room 启播/关播、进房、3 次点赞和 1 条弹幕通过；Query 返回 viewer=1 / likes=3 及同一条弹幕 |
| Redis 暂停 | Worker `/ready`=503、`/health`=200；Query `/ready`、房间、统计、历史读取均为 200 |
| Redis 恢复 | Worker 自动恢复 `/ready`=200 |
| Worker 重启 | 正常退出码 0，停止耗时约 0.29s；重启就绪 200，Query 点赞仍为 3 |
| 房间/消息投影定向删除后重建 | 仅删除本轮测试房间的 Query 卡片和消息；batch=1 连续重建两次，每次 users=1 / rooms=1 / danmaku=1 / gifts=0；房间 CLOSED，消息仅 1 行 |
| Query 实际数据库权限 | 自有投影可读；Room 源表读取、Query 投影写入均被拒绝 |

测试房间 `room_id=1` 已关播、离房，保留测试数据以便检查；没有清空融合数据卷。代码、未提交改动和切换前数据库快照另存于本机私有备份，凭据与 Cookie 不进入验收文档或 PR。
