# G02：点赞、收藏持久化验收及切换

实现分支 `fix/g02-interaction-durability` 从 `origin/main@3903bfa` 创建，独立工作区 `/home/xin/work/LumiFlow-g02`。不包含原工作区的 Query/Worker 改动。实现提交 [ae08318](https://github.com/fff-rick/LumiFlow/commit/ae083182c1f02c0dd807a679427dba01ab806226)，独立 [PR #18](https://github.com/fff-rick/LumiFlow/pull/18)（新增压测门槛未通过，待修复复测）。

**最新结论：本轮完整测试未通过。** 已补 [19 组测试案例](CASES.md) 和 [k6 实测报告](LOAD-REPORT.md)；跨视频并发触发 MySQL 死锁，热门视频 30 VU 延迟超标。最终 SQL/重启对账通过不能替代请求零错误门槛。

## 写入保证

公开 PUT/DELETE 点赞、收藏接口调用已有 MySQL `SetAction` 事务：锁定公开视频和行为记录，同时提交 `interaction_action`、`video_stat` 及用户兴趣失效。事务失败返回错误；事务提交后才允许返回成功。重复目标状态不再次加减计数。

提交后（包括重复请求）删除 Feed 计数缓存，避免并发完成顺序不同导致旧快照覆盖新快照。清理使用脱离请求取消的 300ms 上下文；缓存错误不重新执行业务写入。Redis 失败由缓存写入指标 `stat_invalidate` 记录；热榜、站内通知仍为原有尽力处理，不影响权威行为状态。

新展示缓存为 `video:stat:v2:{video_id}`，缺失时由 Feed 批量读数据库重建。公开读取不再从旧 Redis 行为状态、v1 JSON 或分片增量恢复计数。旧异步代码只保留用于隔离复现和旧消息兼容，公开 Router 不再装配 `WithAsyncActionPipeline`。

**一致性边界**：接口响应来自已提交的事务，用户是否点赞/收藏从数据库读取。展示计数仍为短期缓存：其他 API 实例的 L1 最多 2 秒；Redis 快照最多 18 秒（15 秒加抖动）。缓存失效失败、进程在提交后退出、并发读回填可能短暂展示旧计数；稳定数据库状态在最后一次旧快照回填后最多约 20 秒收敛。跨实例即时强一致不在本次保证内。缓存失效或新进程、缓存重建均不影响已提交的数据。已有幂等键仅记录最近一次请求；跨越后续状态变更的旧请求按现有目标状态语义处理，没有新增永久响应账本。

## 复验

需要 Docker Compose 和 Go（含 race 编译工具链）。在仓库根目录运行：

```bash
bash acceptance/g02/run.sh
```

脚本启动独立 MySQL 8.4、Redis 7.4 和 Kafka 4.3.1，默认端口为 `13362`、`16382`、`19094`，可分别用 `G02_MYSQL_PORT`、`G02_REDIS_PORT`、`G02_KAFKA_PORT` 覆盖。测试只接受名为 `fluxfeed_g02*` 的专用数据库。API 在测试子进程中通过正式 `Router.Register` 装配；响应丢失注入包装器仅编译在 `_test.go` 中。

| 故障/场景 | 核验 |
| --- | --- |
| 首次点赞/收藏；相同键和无键重复请求 | 立即有持久化事实，计数为 1，提交后 Redis 展示缓存被删除 |
| 点赞/取消、收藏/取消并发 | 各 32 个混合 PUT/DELETE；所有响应成功，行为唯一，计数等于有效记录数且非负 |
| 提交后丢响应 | 完整处理请求后关闭 HTTP socket；重试前检查生效，重试不重复计数；同时覆盖取消 |
| 数据库事务失败 | 临时移除测试视频统计行，让事务在状态更新后失败；行为回滚、展示缓存未删除；恢复后原键可重试 |
| Kafka 不可用、Redis 不可用、两者同时不可用 | 分别指向拒绝连接的地址；PUT/DELETE 和重试仍以真实 SQL 为准，接口成功无丢写 |
| API 强制终止、重启和缓存重建 | SIGKILL 测试子进程、清新缓存、保留计数 999 的旧 JSON/分片；重新启动后 Feed 状态、计数与 SQL 一致 |
| 故障期间写入后恢复 | 重启 API、清理展示缓存，先读 Feed 验证持久化状态，再取消并核对 Feed 与 SQL |
| 提交时请求取消；Redis 清理报错 | 单元测试核验只写数据库一次、清理发生在提交后且带超时；提交失败不触碰缓存 |
| Redis 删除失败 | 本实例 L1 仍被清除，错误向上返回供服务忽略及指标记录 |

全模块检查另运行：

```bash
cd FluxFeed/apps/api
go test ./...
go vet ./...
go build ./cmd/feed ./cmd/worker
```

本机的 `/home/xin/work/.git` 是无效父目录仓库，Go 自动探测 VCS 会在该目录失败。本轮 vet/build 使用 `-buildvcs=false` 完成，不修改项目构建配置。普通 clone 可运行上面的默认命令。

脚本默认保留验收依赖供检查。本轮验收后已执行以下命令，只清理本包容器：

```bash
docker compose -f acceptance/g02/compose.yaml down --volumes
```

## 上线切换：先排空旧动作，再开放同步写

1. **暂停互动写入并等待在途请求结束**。在网关临时收敛两个路径 `/api/videos/*/like`、`/api/videos/*/favorite` 的 PUT/DELETE（包含 BFF 转发），保留读流量。停止所有旧 API/旧写生产者，防止灰度期间继续发出旧动作。记录旧镜像、配置、队列水位和数据库快照；保留 Redis 原始数据用于差异核对。
2. **保持旧 Worker 排空旧动作**。Kafka 按实际 `interaction_topic` 和 `counter_group` 配置检查（默认 `fluxfeed.interaction`、`fluxfeed-counter`）：各分区 `CURRENT-OFFSET` 到达停止生产时记录的 `LOG-END-OFFSET`，并确认无执行中事务、重试或提交错误，连续两次采样稳定。示例：

   ```bash
   kafka-consumer-groups.sh --bootstrap-server "$BROKERS" \
     --group fluxfeed-counter --describe
   ```

   若部署实际使用 RabbitMQ，检查配置中的 `action_changed_queue`；示例 YAML 为 `fluxfeed.interaction.action_changed`，代码空配置默认是 `gcfeed.interaction.action_changed`。`messages_ready` 和 `messages_unacknowledged` 都必须为 0；不要只看 ready。
3. **核对死信和最终状态**。Kafka 的 `<interaction_topic>.dlq` 包含 `consumer_group` 等头信息；lag=0 不能证明动作全部成功。按原始事件来源、顺序及最后有效目标状态处理失败记录，确认无待补偿项。旧动作没有可比较版本，禁止在新写入开放后盲目回放历史消息。RabbitMQ 同样核对重试、死信、消费错误。未知来源的 Redis 差异只作审计，不能当业务事件补写。
4. **核对数据库计数**。暂停写入期间执行以下只读查询；结果应为空。缺失统计行或不一致时，先保留快照并核对已落库行为，确认后按 `interaction_action.status=1` 重算 `video_stat`，再执行查询。无消息来源的 Redis 差异不能直接补写成业务事实；死信中的旧动作也不能在开放新写入后直接重放。

   ```sql
   SELECT v.id, vs.like_count, vs.favorite_count,
          COALESCE(a.likes, 0) AS durable_likes,
          COALESCE(a.favorites, 0) AS durable_favorites
   FROM video v
   LEFT JOIN video_stat vs ON vs.video_id = v.id
   LEFT JOIN (
       SELECT video_id,
              SUM(action_type = 'LIKE' AND status = 1) AS likes,
              SUM(action_type = 'FAVORITE' AND status = 1) AS favorites
       FROM interaction_action GROUP BY video_id
   ) a ON a.video_id = v.id
   WHERE vs.video_id IS NULL
      OR vs.like_count <> COALESCE(a.likes, 0)
      OR vs.favorite_count <> COALESCE(a.favorites, 0);
   ```

5. **部署全部 API 实例并重建缓存**。保持写入暂停，替换全部旧 API，确认没有实例仍启用异步选项；重启清空进程 L1。首次部署使用新 `video:stat:v2:*` 命名空间，保留旧 v1 和行为/分片键作核对；若反复部署验收或已有 v2，按实际 Redis DB 用 SCAN + UNLINK 只清理 `video:stat:v2:*`，不要 FLUSHDB。随后请求 `/api/feed-items?scene=timeline&limit=10` 触发数据库回源和缓存重建，抽查 Feed、视频详情与 SQL。小流量恢复点赞/取消和收藏/取消，再逐步开放。

6. **恢复写入并观察**。先小流量执行点赞→重复→取消、收藏→取消，核对 SQL 和 Feed，再放量。监测数据库锁等待、事务错误率/延迟、缓存失效错误。保持旧 Kafka consumer group 的已提交位点，禁止重置到 earliest；保留 Worker 兼容处理其他事件，禁止另行重放旧动作到新时间线。

如果队列、死信或历史状态尚未核实，保持写入暂停。回退时保留同步事务版本，降低写配额或暂停入口；不能直接退回先 Redis 后 MQ 的成功语义。容量需按实际部署另外测量。

## 前轮写入故障验收结果（2026-11-29）

该轮不执行生产切换或实际生产旧队列排空。故障注入通过专用测试环境及独立 API 子进程完成；拒绝连接覆盖服务不可达，不覆盖网络黑洞/超时耗尽。没有改动前端或 live-platform。

- `bash acceptance/g02/run.sh`：PASS（含 race）；最新 `TestG02DurabilityIntegration` 为 21.47 秒，6 个子场景全部通过。完整输出见 [results.txt](results.txt)。
- `go test ./...`：PASS，未设置外部环境变量的其他可选集成测试按原规则跳过。
- `go vet -buildvcs=false ./...`、`go build -buildvcs=false ./cmd/feed ./cmd/worker`：PASS。
- Go 格式、`git diff --check`、`bash -n` 和 Compose 配置检查：PASS。


## 模块测试案例与 k6 压测

详细操作、预期和自动化映射见 [CASES.md](CASES.md)。用以下两条命令依次运行故障回归和 k6；同一套专用数据库/Redis 上串行执行，避免测试夹具和测量流量互相影响。

```bash
bash acceptance/g02/run.sh
bash acceptance/g02/load.sh
```

k6 默认对热门视频和分散视频各运行 2、10、30 VU，每个 VU 50 次迭代。每次迭代 16 个写请求和 1 个 Feed 读取；全套 4,200 次迭代、67,200 个写请求、4,200 个 Feed 读取，另有每组 24 个参数/鉴权校验。每个 VU 使用独立用户；同一 VU 内用 batch 并发 PUT/DELETE 同一用户的行为。偶数索引用户最终有效，奇数索引用户最终取消，防止“全部没写入、全部为零”也通过对账。

```bash
# 快速冒烟：两个分布各 2 VU × 2 次
G02_LOAD_LEVELS=2 G02_K6_ITERATIONS=2 bash acceptance/g02/load.sh

# 只测热点，或延长每用户迭代数
G02_LOAD_MODES=hot G02_LOAD_LEVELS="2 10 30" G02_K6_ITERATIONS=200 bash acceptance/g02/load.sh
```

门槛默认写请求 p95 < 300ms、p99 < 1000ms；HTTP 错误、业务断言失败、SQL 差异必须为 0，所有预定迭代与请求必须完成。可以通过 `G02_K6_P95_MS`、`G02_K6_P99_MS` 设置事先约定的延迟门槛。某组门槛失败时脚本继续采集剩余组，最终非零退出，不会因一组失败而漏掉其他分布。

每次运行在被 Git 忽略的 `reports/<runID>/` 输出每组 `.log`、`.summary.json`、`.sql.json`：包含延迟/请求率/检查结果、预期与实际行为行数、数据库统计、重启后 Feed 对账和收敛时间。临时 JWT 只写到权限为 0600 的临时夹具文件，完成后由测试清理；报告不包含凭据。脚本创建并清理自己的账号、视频和互动记录，保留依赖容器供检查，清理方式见前文。

测量直接经过真实 FluxFeed Router → 鉴权/Service → MySQL/Redis，并匹配生产连接池 50 open / 10 idle。API 为无 race 的测试子进程，入口配额设为 10,000 RPS 以测试模块；JWT 在夹具准备时签发，未包含登录、BFF、Gateway、浏览器、生产入口限流和整机部署开销。Kafka 启动但同步写入不依赖消费者。结果只描述这台本地机器的固定迭代负载；[per-vu-iterations](https://grafana.com/docs/k6/latest/using-k6/scenarios/executors/per-vu-iterations/) 使用固定用户数和迭代数，不是固定到达率，不能作为系统最大容量或持续 TPS 承诺。
