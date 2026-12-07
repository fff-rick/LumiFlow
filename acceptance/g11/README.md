# G11 基础门禁与已有故障回归

本轮从合并 PR #21 后的 `main@df538c7` 开始，只交付根级基础检查及已有 G02/P6 自动回归。G06、G03、G10 独立推进；路线图中后续浏览器集成、镜像追溯与扫描等完整 G11 工作仍保留。

## 根级 GitHub Actions

| 工作流 | 门禁 | 业务变更路径 |
| --- | --- | --- |
| [live-platform](../../.github/workflows/live-platform-ci.yml) | 保留格式、golangci-lint、vet、测试、契约、架构边界及镜像预构建 | `live-platform/**` |
| [FluxFeed](../../.github/workflows/fluxfeed-ci.yml) | 全模块 race 测试（禁用测试结果缓存）、vet、API/Worker 构建 | `FluxFeed/**` |
| [统一前端](../../.github/workflows/frontend-ci.yml) | Node 22、`npm ci`、test、typecheck、lint、全量依赖审计、生产构建 | `frontend/next-app/**`、`live-platform/doc/contracts/**`、`FluxFeed/docs/**` |
| [已有回归](../../.github/workflows/integration-ci.yml) | 独立 MySQL/Redis/Kafka、G02 故障与并发、P6 投影与消费者就绪、统计发布失败重试 | 两套 Go 服务和统一前端 |

四条工作流均监听目标为 main 的 PR、main push，并支持手动执行。共享路径为根级文件（`*`，例如 Makefile、`.env.example`）、`.github/**`、`scripts/ci/**`、`acceptance/**`、`docs/**`；因此共享契约、部署/网关、CI 或回归脚本变更不会漏掉相关检查。嵌套的 `FluxFeed/.github/workflows` 不能替代根级工作流。

路径过滤与 artifact 行为参照 [GitHub 工作流语法](https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax)及[测试产物说明](https://docs.github.com/en/actions/tutorials/store-and-share-data)。本轮只提交工作流，不修改仓库分支保护规则。

## 复验与隔离边界

在干净 checkout 的仓库根目录运行，需要 Go 1.25.4+、Python 3、Docker Compose 和 race 编译工具链：

```bash
python3 -m unittest discover -s scripts/ci -p '*_test.py'
bash scripts/ci/regression.sh
```

脚本复用 [G02 Compose](../g02/compose.yaml)，固定项目名 `lumiflow-g11-ci`，默认绑定 `127.0.0.1` 的 MySQL `13365`、Redis `16385`、Kafka `19096`。可设置 `G02_MYSQL_PORT`、`G02_REDIS_PORT`、`G02_KAFKA_PORT` 覆盖；同一主机不并行运行此脚本。专用 MySQL 使用空密码，仅限测试，不复用融合系统的数据卷、凭据或网络。`--env-file /dev/null` 阻止自动读取私有根 `.env`，脚本不加载或输出真实凭据。

MySQL 健康检查通过 TCP 对 `fluxfeed_g02` 执行 `SELECT 1`，避免初始化临时 socket 服务提前报告健康。不能用 `mysqladmin ping -h localhost` 替代，否则测试命中 TCP 未就绪窗口时会报 `unexpected EOF`。

脚本显式导出 `G02_MYSQL_TEST_DSN`、`G02_REDIS_TEST_ADDR`、`G02_KAFKA_TEST_ADDR`、`P6_MYSQL_TEST_DSN`、`P6_KAFKA_TEST_BROKERS`，覆盖调用者遗留值，全部指向上述专用依赖。G02 只使用 `fluxfeed_g02` 数据库；P6 自行创建并删除 `lumiflow_p6_test_*` 数据库和独立 topic/group。

- G02 使用原 [run.sh](../g02/run.sh) 的五个测试入口，附 `-race -count=1 -timeout=5m`，显式核对全部 18 个数据库/故障子场景：重复和丢响应、回滚、Kafka/Redis 不可达、API SIGKILL/重启、冷写并发、锁、参数转义、有界死锁重试及提交后副作用。
- P6 对 queryprojection、stats、mq 运行 `-race -count=3 -timeout=90s`。必须看到真实 MySQL 投影、真实空闲 Kafka/积压恢复以及统计发布失败重试各通过三次。
- `go test -json` 事件校验器按包名和测试名计数，拒绝缺失、跳过、失败、未完成或轮次不足；任一子测试跳过也失败。Go 命令自身的非零退出码同样保留。即使 G02 失败，仍继续收集 P6 结果，最终非零退出。
- 每次验收在被忽略的 `acceptance/g11/reports/run-*` 新建目录：源码 SHA、G02/P6 JSONL、stderr、必跑校验结果、依赖启动/故障日志、容器状态及清理日志。CI 无论成功失败均上传，保留 14 天，不上传环境文件。
- EXIT/INT/TERM 时先保存日志，再 `down --volumes --remove-orphans`；CI 的 `always()` 步骤运行独立 cleanup.sh，在 `reports/fallback/` 补采状态和依赖日志后再清理，覆盖原 shell trap 来不及执行的取消情形；清理失败也会阻断。仅清理 `lumiflow-g11-ci` 的专用测试资源。

本轮不重复 k6 容量测量，也不将 P6 单元/集成测试等同于完整融合 Compose 的推流、Redis 暂停、Worker 重启或投影重建业务验收。此前业务证据见 [P6 验收](../../live-platform/doc/operations/p6-query-worker-acceptance.md)；G02 容量与生产切换限制见 [G02 报告](../g02/LOAD-REPORT.md)。

## 本轮结果

正式测试案例及自动化入口见 [CASES.md](CASES.md)。21 个 Python 测试方法覆盖事件校验、真实 shell 脚本的失败编排、信号清理、日志保留及 15 组路径样例，不依赖真实容器，也不替代后续 G02/P6 真实依赖回归。

验证记录见 [2026-12-05 复验报告](VALIDATION-20261205.md)。CI 原始日志及 artifact 见独立 [PR #22](https://github.com/fff-rick/LumiFlow/pull/22) 的 Checks。

C03 已在 PR #22 合并后完成真实单路径验收：五个独立草稿 PR 的 13 条工作流均成功且触发集合精确匹配，产物和清理记录已核对。详见 [2026-12-07 C03 复验报告](VALIDATION-20261207-C03.md)。测试 PR 和临时分支已清理，G11 本轮基础门禁及已有回归的验收闭环完成。
