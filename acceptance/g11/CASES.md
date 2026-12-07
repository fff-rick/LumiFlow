# G11 门禁自动化测试案例

新增测试直接由根级集成工作流的 `unittest discover` 执行，共 21 个测试方法（原有 3 个，新增 18 个），参数化子场景不另计数量。执行命令：

```bash
python3 -m unittest discover -s scripts/ci -p '*_test.py' -v
```

## 事件校验器：7 个方法

入口：[verify_go_tests_test.py](../../scripts/ci/verify_go_tests_test.py)。CLI 案例调用真实校验程序并检查进程退出码。

| 编号 | 测试方法 | 场景及通过标准 |
| --- | --- | --- |
| E01 | `test_passes_including_repetitions` | 完整 run/pass 三轮，按要求接受 |
| E02 | `test_rejects_missing_skipped_failed_incomplete_and_wrong_package` | 缺失、skip、fail、只有 run/只有 pass、同名错误包、包失败，全部拒绝 |
| E03 | `test_rejects_missing_repetition_and_skipped_child` | 三轮只执行一轮、子测试 skip，全部拒绝 |
| E04 | `test_rejects_unfinished_child_and_excess_passes` | 父测试 pass 但子测试未结束、轮次超额，全部拒绝 |
| E05 | `test_cli_accepts_complete_events` | 真实 CLI 接受完整日志，退出 0 并输出 PASS |
| E06 | `test_cli_rejects_empty_malformed_and_truncated_files` | 空文件、非法 JSON、尾部截断、未结束测试，CLI 非零退出且不输出 PASS |
| E07 | `test_cli_requires_positive_count_and_manifest` | 0/负轮次、空必跑清单，CLI 非零退出；覆盖本轮新发现的两个假通过缺口 |

## 回归脚本及兜底清理：11 个方法

入口：[regression_test.py](../../scripts/ci/regression_test.py)。每个测试复制真实 `regression.sh` 和校验器到带空格路径的临时 checkout；[命令替身](../../scripts/ci/fixtures/command.py)只模拟 go/docker/git，输出固定[测试事件](../../scripts/ci/fixtures/events.json)，不会调用真实 Docker 或读取私有凭据。其他 shell 工具及 Python 校验程序真实执行。

| 编号 | 测试方法 | 场景及通过标准 |
| --- | --- | --- |
| S01 | `test_success_overrides_stale_addresses_and_preserves_logs` | 正常完成；覆盖调用者遗留测试地址，使用自定义专用端口；保存 JSONL/stderr/校验/依赖日志；不读取临时 `.env`，保留无关文件 |
| S02 | `test_startup_failure_still_collects_logs_and_cleans` | Compose up 非零退出；Go 不运行，仍采集依赖日志和执行 down，整体失败 |
| S03 | `test_go_failure_continues_p6_and_preserves_nonzero_status` | Go 输出全部 pass 但进程非零退出；P6 继续，日志保留，整体仍失败 |
| S04 | `test_zero_exit_cannot_hide_skip` | Go 返回 0 但事件含 skip；校验阻断，P6 继续，完成清理 |
| S05 | `test_zero_exit_cannot_hide_missing_test` | Go 返回 0 但遗漏必跑测试；整体失败并清理 |
| S06 | `test_zero_exit_cannot_hide_insufficient_p6_rounds` | P6 返回 0 但只执行两轮；整体失败并清理 |
| S07 | `test_cleanup_failure_fails_an_otherwise_successful_run` | 测试全通过但 down 失败；最终非零退出，保留清理错误日志 |
| S08 | `test_sigterm_collects_logs_and_cleans` | 等待 fake Go 运行后向脚本进程组发 SIGTERM；退出 143，采集日志并执行 down |
| S09 | `test_new_run_does_not_overwrite_failed_evidence` | 失败后成功复跑；生成两个目录，前轮文件内容逐字节不变 |
| S10 | `test_fallback_collects_evidence_before_removing_resources` | 模拟原 shell 没有执行 trap，真实执行 cleanup.sh；先采集 ps/logs 再 down，保留原轮次日志 |
| S11 | `test_fallback_cleanup_failure_is_blocking_and_keeps_evidence` | 兜底 down 失败；非零退出且采集到的状态、依赖和清理日志保留 |

S01～S08 同时核对命令末尾顺序为 ps → logs → down，down 包含 `--volumes --remove-orphans`，Compose 始终指定 `/dev/null` 环境文件与专用项目。替身验证的是脚本编排；真实服务和实际资源清理仍由 G02/P6 集成回归及 CI 验收确认。

## 工作流配置：3 个方法

入口：[workflows_test.py](../../scripts/ci/workflows_test.py)。只处理仓库当前使用的根级 `*` 和目录前缀 `/**` 两类路径，遇到其他通配符会失败；不实现完整 GitHub YAML/路径规则，完整语法仍用 actionlint 检查。

| 编号 | 测试方法 | 场景及通过标准 |
| --- | --- | --- |
| W01 | `test_pr_and_push_filters_match_and_manual_execution_remains_available` | 四条工作流 PR/push 路径一致、目标 main，并保留手动入口 |
| W02 | `test_business_and_shared_path_matrix` | 15 组路径包含业务、两类契约、Gateway、部署、根共享文件、CI 脚本及两个不相关路径；触发集合与约定一致 |
| W03 | `test_failures_are_blocking_and_evidence_and_cleanup_run_always` | 不允许 continue-on-error；清理和产物步骤有 always，产物缺失报错，保留删除专用卷的清理命令 |

## GitHub 实际验收

| 编号 | 操作 | 通过标准 | 证据/安排 |
| --- | --- | --- | --- |
| C01 | 临时草稿 PR 在 `TestG02DurabilityIntegration` 注入 t.Skip，其他逻辑保持候选实现 | Go 成功但回归工作流失败；P6 仍完成三轮；失败 artifact 可下载且包含 skip、依赖日志和清理日志 | 已通过：[PR #23 第一次运行](https://github.com/fff-rick/LumiFlow/actions/runs/47498626181/attempts/1)；临时 PR 不合并，验后关闭并删除分支 |
| C02 | 对上述回归单独重新运行，进入集成步骤后普通取消 | 工作流为 cancelled；清理 fallback 成功，artifact 上传成功；核对实际日志，不以配置存在推断成功 | 修复后已通过：[取消验收](https://github.com/fff-rick/LumiFlow/actions/runs/47499257233)；不模拟 runner 强制丢失 |
| C03 | 工作流进入 main 后，分别提交只有 FluxFeed、前端、Gateway/部署、契约、根共享文件变更的临时 PR | 实际触发集合符合 W02；测试 PR 不夹带工作流变更 | 已通过：PR #22 合并后实际创建草稿 PR #24～#28，13 条工作流全部成功且触发集合精确匹配；见 [C03 复验报告](VALIDATION-20261207-C03.md) |

本轮不新增重复的 G02/P6 业务测试。真实业务用例与一致性边界继续使用 [G02 案例](../g02/CASES.md)及 [P6 验收](../../live-platform/doc/operations/p6-query-worker-acceptance.md)。
