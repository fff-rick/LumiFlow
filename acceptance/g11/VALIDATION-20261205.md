# G11 基础门禁复验（2026-12-05）

后续记录：PR #22 已于 2026-12-07 合并，当时等待的 C03 已完成，最新证据见 [C03 复验报告](VALIDATION-20261207-C03.md)。以下保留当时执行过程与状态。

基线：`main@df538c78dc4107084f25cf76867b5306ae4a927b`（PR #21 已合并）。候选分支：`feat/g11-ci-regression`；独立工作区：`/home/xin/work/LumiFlow-g11`。本地验证使用该基线加本轮提交差异，GitHub 干净 runner 的准确源码 SHA 保存在回归 artifact 的 `source-sha.txt`。

实现提交：[5d777d6](https://github.com/fff-rick/LumiFlow/commit/5d777d680373b75dc265d1c9c98fb9da8a0a4e0f)；独立 [PR #22](https://github.com/fff-rick/LumiFlow/pull/22)。GitHub 干净 runner 的最终结果以该 PR 最新 Checks 为准。

## 已完成的本地验证

| 检查 | 结果 |
| --- | --- |
| live-platform 原有格式、golangci-lint v2.11.0、vet、全模块测试、Python 发布记录测试、契约、边界 | 全通过；Lint 0 issues |
| live-platform Dockerfile 全部角色构建 | 通过，未发布镜像；临时本地镜像标签验后清理 |
| FluxFeed `go test -race -count=1 ./...`、vet、API/Worker 构建 | 全通过 |
| 前端 `npm ci`、10 项测试、typecheck、lint、全量审计、生产构建 | 全通过；审计 0 告警 |
| G02 真实依赖故障及仓储回归 | 23 个指定入口/子场景全部通过；含其他单元子场景共 25 次 pass，无 skip |
| P6 queryprojection/stats/mq 三轮 race 回归 | 三个必跑用例各 pass 三次；所选包共 120 次 pass，无 skip |
| 必跑事件校验器自测 | 三组自测通过，覆盖缺失、跳过、失败、未完成、错误包名、轮次不足及跳过子场景 |
| 工作流语法与路径 | actionlint v1.7.11 通过；PR/push 规则一致，10 组变更路径样例通过 |
| 启动失败清理 | 刻意占用专用 MySQL 端口，启动非零退出，故障日志保留，已创建的专用资源清理成功 |
| 格式与 shell | `git diff --check`、`bash -n` 通过 |

本地工具为 Go 1.25.4、Node 22.22.1、npm 9.2.0、Docker 29.8.0、Compose 5.5.1。干净工作区不含 `.env`、旧 node_modules 或融合系统数据卷；前端使用 `npm ci`，集成服务从独立空数据启动。Go 本地 vet/build 使用 `-buildvcs=false` 避开此机器无效的父目录仓库；CI 普通 checkout 仍保留默认 VCS 检查。

路径样例核验：只改 FluxFeed 触发 FluxFeed + 集成；只改前端触发前端 + 集成；Gateway/部署改动触发 live-platform + 集成；live-platform HTTP 契约触发 live-platform + 前端 + 集成；Makefile、`.env.example`、根工作流、CI 脚本、G02 Compose、根 docs 分别触发全部四条。

## 审计门禁发现并修复的锁文件问题

首次干净安装后，全量审计阻断：`cross-spawn@7.0.6` 存在 critical 告警，两处 `minimatch@11.0.9` 存在 low 告警。仅更新锁文件中的兼容传递依赖：`cross-spawn@7.1.2`、两处 `minimatch@11.0.10`；不修改 Next.js/React 版本或应用逻辑。再次 `npm ci` 后完整前端检查通过、审计为 0。

修复版本依据：[cross-spawn 公告](https://github.com/advisories/GHSA-w3gc-668g-rf8f)、[minimatch 公告](https://github.com/advisories/GHSA-3924-r96c-gp9w)。没有降低审计级别或忽略开发依赖。

## 证据、资源与边界

最终复跑曾实际捕获 MySQL 启动竞态：原 `mysqladmin ping -h localhost` 被初始化临时 socket 服务满足，G02 在最终 TCP 服务就绪前报 `unexpected EOF` / `invalid connection`。失败的测试事件、依赖时间线和清理日志已保留；修复为通过 TCP 查询 `fluxfeed_g02`，不使用增加 sleep 或重试 Go 测试掩盖失败。修复后连续两次从空依赖启动复验，每次 G02 25 次 pass、P6 120 次 pass、无 skip，并完整清理资源。

本地原始测试事件、依赖故障日志和清理记录保存在被忽略的 `acceptance/g11/reports/`，每次正式脚本执行使用独立 `run-*` 子目录；其他本地检查日志另存其 `local-checks/`。CI 的 regression artifact 按 run ID/attempt 命名并保存 14 天，成功和失败均上传，可从独立 PR 的 Checks 下载。准确复验命令、测试环境变量与清理机制见 [README](README.md)。

本轮结束后只清理专用 `lumiflow-g11-ci` 容器、网络和数据卷，未操作融合数据。原工作区继续保留 `README.md` 修改、未跟踪 `.codegraph/` 及 stash `5f6da3c7ca5502955acc1597ec7299bf4a053d1b`。私有根 `.env` 未复制、提交或打印。

G11 总体保持**实施中**，本轮仅交付基础检查及已有 G02/P6 回归自动化。未重跑 k6 容量测量、完整浏览器/推流/生产切换验收，未修改分支保护规则；G06、G03、G10 后续独立交付。


## 正式测试补充与反向验收

新增正式测试提交 `7c8d360`；取消日志修复提交 `6e6680e`。现有 3 个测试方法扩展为 **21 个（新增 18 个）**：事件校验 7 个、回归/兜底清理 11 个、工作流配置 3 个，包含 15 组路径样例。全部通过，完整步骤、预期和入口见 [CASES.md](CASES.md)。脚本测试只在临时 checkout 中运行真实 shell/Python 与命令替身，不启动真实 Docker，不替代 G02/P6 业务回归。

新增 E07 首次执行实际报出两个失败：空日志在运行轮次为 0 或必跑清单为空时被接受。校验器现在要求正轮次及非空清单；修复前后的日志保存在 `reports/formal-tests/`。

| 验收 | 实际结果 | 证据 |
| --- | --- | --- |
| C01：真实必跑测试 Skip | 临时 PR #23 注入 t.Skip；G02 18 pass / 1 skip，Go 各包 pass，但回归工作流正确失败；P6 120 pass；失败 artifact、清理均成功 | [run 47498626181 / attempt 1](https://github.com/fff-rick/LumiFlow/actions/runs/47498626181/attempts/1)，artifact `g11-regression-47498626181-1` |
| C02：修复前普通取消 | 工作流 cancelled，fallback 清理和上传成功，但原 shell trap 未执行完成，artifact 缺少状态/依赖/清理文件，验收发现缺口 | [同 run / attempt 2](https://github.com/fff-rick/LumiFlow/actions/runs/47498626181/attempts/2)，artifact `g11-regression-47498626181-2` |
| C02：修复后普通取消 | 独立 cleanup.sh 在 always 步骤中先采集状态/依赖日志再删除资源；artifact 包含三个运行容器状态、102,120 字节依赖日志和移除记录；清理及上传步骤 success | [run 47499257233](https://github.com/fff-rick/LumiFlow/actions/runs/47499257233)，artifact `g11-regression-47499257233-1` |
| C03：真实单路径 PR | 15 组配置样例已自动检查；实际 GitHub 单路径 PR 触发仍待工作流进入 main 后执行，当前 PR 携带 .github 修改会使所有工作流触发 | 不将配置检查或临时 PR #23 的全触发当作单路径验收通过 |

上述 GitHub 原始 artifact、jobs JSON、工作流日志和核对结果均已下载至本地被忽略的 `reports/probe-*/`。临时 PR #23 仅用于故障注入，验后关闭、删除临时分支及工作区；正式 PR #22 的交付分支不包含 t.Skip 注入。最终正常结果以 PR #22 最新四项 Checks 为准。
