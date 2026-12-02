# G02 模块测试与 k6 结果（2026-11-29）

**本轮未通过完整验收门槛。** 热门视频 30 VU 的延迟超标；分散视频 10/30 VU 触发 MySQL 死锁并返回 500。六组最终 SQL 与重启 Feed 对账一致，但这不能替代请求零错误门槛。G02 状态改回待验收。

## 环境与负载

- Linux WSL2，8 个可用逻辑 CPU；Docker Desktop 29.8.0；k6 2.2.0。
- 真实 MySQL 8.4 / Redis 7.4 / Kafka 4.3.1；独立 `fluxfeed_g02` 数据库，无其他压测同时运行。
- FluxFeed 正式 Router、鉴权、Service、Repository；无 race 的独立 API 子进程，SQL 池 50 open / 10 idle，入口配额 10,000 RPS。登录/JWT 签发和夹具准备在测量前完成。
- hot：所有用户写同一视频；spread：每个用户写自己的视频。每组 50 次迭代/VU，包含同一用户的 batch 并发。每次 16 写 + 1 Feed 读；最后一半用户有效、一半取消。
- 默认门槛：写请求 p95 < 300ms、p99 < 1000ms；HTTP/业务断言错误 0；迭代及请求数完整；SQL 行数/状态/计数和重启 Feed 相符。

## 结果

下表仅统计 `phase=load` 请求，共 **71,400** 次（67,200 写、4,200 Feed 读）；24 个参数/鉴权案例在每组 setup 中单独执行，六组均通过。RPS 是该组实测负载请求率，p95/p99 只统计写请求的 HTTP 耗时。业务断言失败可能与 HTTP 错误重合，不应将两列相加。

| 分布 | VU | 负载请求 | 请求/秒 | 写 p95 / p99（ms） | HTTP 错误 | 断言失败 | 最终 SQL/重启 Feed | 全部门槛 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | --- | --- |
| hot | 2 | 1,700 | 151.33 | 41.24 / 50.78 | 0 (0.000%) | 0 | 通过 | [通过](evidence/hot-2vu.summary.json) |
| hot | 10 | 8,500 | 136.18 | 249.39 / 322.59 | 0 (0.000%) | 0 | 通过 | [通过](evidence/hot-10vu.summary.json) |
| hot | 30 | 25,500 | 141.45 | 828.55 / 1248.29 | 0 (0.000%) | 0 | 通过 | [未通过](evidence/hot-30vu.summary.json) |
| spread | 2 | 1,700 | 187.43 | 41.02 / 57.94 | 0 (0.000%) | 0 | 通过 | [通过](evidence/spread-2vu.summary.json) |
| spread | 10 | 8,500 | 477.82 | 88.44 / 117.70 | 19 (0.224%) | 19 | 通过 | [未通过](evidence/spread-10vu.summary.json) |
| spread | 30 | 25,500 | 724.54 | 172.70 / 237.91 | 169 (0.663%) | 174 | 通过 | [未通过](evidence/spread-30vu.summary.json) |

每组 SQL 原始证据在 `evidence/<mode>-<VU>vu.sql.json`，包含实际/预期行为行数、统计及收敛耗时。完整指标与门槛判定见上表链接。来源批次登记在 [manifest.json](evidence/manifest.json)。报告选用串行测量数据；早期与回归同时运行的热门视频 2/10 VU 数据未纳入，已单独重测。诊断复测保留失败，不提高门槛掩盖错误。

## 已定位问题

1. **分散视频首次创建互动时发生死锁并返回 500。** API 日志显示 `interaction/gorm.go` 中 `tx.Create(&action)` 返回 `1213 (40001)`；InnoDB 最近死锁快照显示两个事务在 `interaction_action.uk_user_video_type` 持有 gap 锁并等待插入，最终回滚其中一个事务。当前仓储先 `SELECT ... FOR UPDATE` 查询缺失行为再插入；不同视频之间的视频行锁无法串行化这组首次插入。[API 证据](evidence/deadlock-api.txt)、[InnoDB 证据](evidence/innodb-deadlock.txt)。
2. **热门视频 30 VU 延迟不满足本次门槛。** p95 828.55ms、p99 1248.29ms；负载请求率约 141.45/s。共享视频行在事务中被锁定，与并发升高后延迟增长的现象一致；尚未用 profiler 分离数据库、网络、日志和 CPU 成本，不能据此给出最大 TPS。

最终状态核验只证明全部请求结束后，明确最后目标与持久化结果相符；压测中的后续成功写入可能修复先前失败请求的状态，因此不能将最终对账通过解释成所有请求都成功。本轮不修改业务实现；死锁处理和热点容量优化需修复后重新执行相同门槛。

## 其他检查

- 现有故障回归（race）通过，独立 Router 集成测试 22.56 秒：[完整输出](evidence/fault-regression.txt)。这组原有并发测试集中在同一视频，未覆盖本轮发现的跨视频首次插入死锁。
- FluxFeed `go test ./...`、`go vet -buildvcs=false ./...`、`go build -buildvcs=false ./cmd/feed ./cmd/worker` 通过。k6 为显式启用的集成测试，默认 Go 测试不会运行压测，不能将默认测试通过解释成压测通过。
- shell 语法、Go 格式、Compose 配置、提交空白检查通过。
- 原始报告选择与批次来源见 [manifest.json](evidence/manifest.json)。热点 2/10 VU 使用单独串行重测结果，排除了前期与故障回归重叠的测量；分散 10/30 VU 使用带诊断信息的复测结果。所有选入组的请求计划和门槛相同。

## 执行与后续

```bash
# 原有故障回归（race）
bash acceptance/g02/run.sh
# 完整矩阵：任一失败最终非零退出，仍采集全部六组
bash acceptance/g02/load.sh
# 定位跨视频首次写死锁
G02_LOAD_MODES=spread G02_LOAD_LEVELS="10 30" bash acceptance/g02/load.sh
```

下一步先修复跨视频首次创建时的锁竞争，保留多用户/多视频的并发回归，再按同一门槛复测；热点延迟单独评估。测试案例见 [CASES.md](CASES.md)，参数、产物、切换步骤及已知边界见 [README.md](README.md)。

本轮未验证固定到达率饱和点、长时间稳定性、多 API 实例、BFF/Gateway、生产限流和生产旧队列切换。结果不能直接作为生产容量承诺。
