# G11 基础门禁复验（2026-12-05）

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
