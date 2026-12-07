# G11 C03：真实单路径草稿 PR 验收（2026-12-07）

**结论：本轮 C03 已验收。** 五类代表性单路径草稿 PR 实际触发集合与预期完全一致，13 条工作流全部成功，无漏触发或多触发。

基线为 PR #22 已合并的 `main@4c86f2bb907ace14227757c8d6d588f82a6031f2`。五个测试分支都直接从该提交创建，每个只有一个文件的注释变更，未修改 `.github` 或运行行为；通过 PR Files API 核对差异、通过 workflow runs API 核对实际触发和提交 SHA。草稿 PR 采用默认 pull_request 事件执行，没有手动补触发工作流。

## 实际触发与执行结果

| 草稿 PR | 唯一变更文件 | PR head | 实际工作流及证据 | 结果 |
| --- | --- | --- | --- | --- |
| [#24](https://github.com/fff-rick/LumiFlow/pull/24) | `FluxFeed/README.md` | `86e1a4e` | [FluxFeed](https://github.com/fff-rick/LumiFlow/actions/runs/47783742265)、[集成回归](https://github.com/fff-rick/LumiFlow/actions/runs/47783742202) | 2/2 成功，集合精确匹配 |
| [#25](https://github.com/fff-rick/LumiFlow/pull/25) | `frontend/next-app/README.md` | `60b91af` | [集成回归](https://github.com/fff-rick/LumiFlow/actions/runs/47783770555)、[前端](https://github.com/fff-rick/LumiFlow/actions/runs/47783770545) | 2/2 成功，集合精确匹配 |
| [#26](https://github.com/fff-rick/LumiFlow/pull/26) | `live-platform/docker-compose.integration.yml` | `20ae7bf` | [集成回归](https://github.com/fff-rick/LumiFlow/actions/runs/47783798111)、[live-platform](https://github.com/fff-rick/LumiFlow/actions/runs/47783798050) | 2/2 成功，集合精确匹配 |
| [#27](https://github.com/fff-rick/LumiFlow/pull/27) | `live-platform/doc/contracts/http-api-v1.md` | `e201ecb` | [前端](https://github.com/fff-rick/LumiFlow/actions/runs/47783816660)、[live-platform](https://github.com/fff-rick/LumiFlow/actions/runs/47783816549)、[集成回归](https://github.com/fff-rick/LumiFlow/actions/runs/47783816539) | 3/3 成功，集合精确匹配 |
| [#28](https://github.com/fff-rick/LumiFlow/pull/28) | `Makefile` | `41e3c39` | [前端](https://github.com/fff-rick/LumiFlow/actions/runs/47783841277)、[集成回归](https://github.com/fff-rick/LumiFlow/actions/runs/47783841202)、[FluxFeed](https://github.com/fff-rick/LumiFlow/actions/runs/47783841161)、[live-platform](https://github.com/fff-rick/LumiFlow/actions/runs/47783841142) | 4/4 成功，集合精确匹配 |

部署文件代表 `live-platform/**` 路径；契约文件额外触发前端；根 Makefile 触发全部四条。它们是本轮约定的五个代表路径，不声称穷举所有文件或完成浏览器业务验收。

## 真实依赖回归产物

五份 artifact 均已实际下载并检查，不能只根据工作流绿色判断用例执行。每份均满足：

- 21 项 Python 正式测试完成；G02 25 run / 25 pass，P6 120 run / 120 pass，无 skip/fail。
- G02 的 23 个必跑入口/子场景全部通过，P6 的三个必跑用例各通过三轮。
- 正常回归、always 兜底清理、artifact 上传步骤均 success；run 目录有依赖状态、日志与容器/网络移除记录，fallback 清理记录存在。

| PR | 集成 artifact | 实际 checkout SHA |
| --- | --- | --- |
| #24 | [g11-regression-47783742202-1](https://github.com/fff-rick/LumiFlow/actions/runs/47783742202/artifacts/16042629224) | `40af2f806fadd81e11ded778df788823a1f51746` |
| #25 | [g11-regression-47783770555-1](https://github.com/fff-rick/LumiFlow/actions/runs/47783770555/artifacts/16044132113) | `0975e38de002b2445f7780c7b2568ca5b399b9bc` |
| #26 | [g11-regression-47783798111-1](https://github.com/fff-rick/LumiFlow/actions/runs/47783798111/artifacts/16043409914) | `f6a95e92addd247784f2b47daaaf67ee697bd9b8` |
| #27 | [g11-regression-47783816539-1](https://github.com/fff-rick/LumiFlow/actions/runs/47783816539/artifacts/16044100597) | `bbbf32ddb82119bfda96273dbe61d6bb30dd6703` |
| #28 | [g11-regression-47783841202-1](https://github.com/fff-rick/LumiFlow/actions/runs/47783841202/artifacts/16044246373) | `397d592912511df0a62188676c7df8dade69fada` |

GitHub artifact 保留 14 天。原始 PR/Files/工作流 API 快照、完整集成日志及产物、核对汇总和 SHA-256 清单另存于被忽略的 `acceptance/g11/reports/c03-20261207/`，保留在独立验收工作区 `/home/xin/work/LumiFlow-g11-c03`。

## 清理与任务状态

- 测试 PR #24～#28 均已关闭，merged=false；对应五个本地与远端 `test/g11-c03-*` 分支已删除，没有将测试注释合并到 main。
- 集成服务位于各自独立 GitHub runner，五次专用容器、网络和卷清理步骤均成功。本机没有为这次验证启动依赖容器。
- 原工作区分支、README 未提交内容、`.codegraph/` 未跟踪状态及 stash `5f6da3c7ca5502955acc1597ec7299bf4a053d1b` 均保留；真实 `.env` 未读取、打印或提交。
- G11 基础门禁及已有 G02/P6 自动化的 C01、C02、C03 已完成本轮验收。G11 总体仍为“实施中”，完整浏览器集成、镜像追溯及扫描等后续工作不由本报告声明完成。后续业务任务按 G06、G03、G10 独立推进。
- 本报告只更新案例与证据，不修改应用、工作流、分支保护或生产部署。
