# G01 / G14 本阶段验收包

本包用于验收 G01 送礼恢复与 G14 依赖/构建修复，覆盖真实前端 → BFF → 网关 → 身份桥接 → Commerce → MySQL，并在小规模并发下对账。2026-11-28 本地完整执行通过，结果见文末及[路线图第 14 节](../../docs/生产级差距评估与升级路线图.md)。这里的 k6 结果不替代 G13 全平台容量验收。

所有命令默认从 `/home/xin/work/LumiFlow` 执行。先运行功能用例，再压测，最后运行停播用例。不得并行运行这些步骤，也不要同时充值或操作同一批测试账号。

## 文件用途

| 文件                                                  | 用途                                                                                   | 执行或使用方式                                                                           |
| ----------------------------------------------------- | -------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------- |
| `config.example.json`                                 | 统一入口、MySQL 容器/分库、测试账号、礼物与负载参数模板                                | 复制成同目录 `config.local.json` 后编辑，不直接执行                                      |
| `../../frontend/next-app/acceptance/support.mjs`      | 准备测试账号/钱包/房间；真实 MySQL 查询；k6 前后快照与强制账目断言；也供浏览器用例导入 | `node frontend/next-app/acceptance/support.mjs prepare`、`before RUN_ID`、`after RUN_ID` |
| `gift-load.js`                                        | k6 同键并发、主动新意图、参数冲突、错账号拒绝、钱包和房间混合负载                      | `k6 run acceptance/g01-g14/gift-load.js`，必须先设置本次 `G01_RUN_ID` 并生成 baseline    |
| `../../frontend/next-app/acceptance.config.ts`        | 独立 Playwright 配置，连接已启动的真实系统，无模拟服务器、无自动启动服务               | `cd frontend/next-app && npx playwright test --config=acceptance.config.ts`              |
| `../../frontend/next-app/acceptance/g01-real.spec.ts` | 13 个真实链路浏览器用例，其中 12 个常规用例、1 个最终停播用例                          | 默认执行 12 项，`G01_STOP_ONLY=1` 时单独执行最终停播项                                   |
| `.gitignore`                                          | 忽略本地凭据配置与报告目录                                                             | Git 自动使用，不执行                                                                     |
| 本文                                                  | 用例矩阵、准备步骤、验收门槛与反馈清单                                                 | 按下文顺序执行                                                                           |

## 1. 环境和配置

需要：Node.js 22、npm、Docker CLI、已安装 Chromium 的 Playwright、可用的 k6。项目原有的 Go 检查另需 Go 1.25+。k6 使用本机命令，不依赖远程 JS 模块，也不额外安装 npm 包。

先在独立的验收环境启动当前候选工作区的完整融合栈，启动方式见[根级 README](../../README.md)。验收必须运行正式前端镜像，配置 `baseURL` 指向统一入口，不能指向旧版直连 API，也不能使用原模拟上游的 `18180` 端口。浏览器需要 HTTPS 或 localhost / 127.0.0.1 安全上下文。

这些用例会创建测试账号和订单、开发充值、临时下架指定礼物，并最终关闭指定测试房间。A07 会在 finally 中恢复礼物上架，A08 不重新开播。使用专用账号、房间和测试栈；测试不删除账目，不清空任何数据库。MySQL 查询通过 Docker exec 使用容器已有的 `MYSQL_ROOT_PASSWORD`，要求是包含这些项目分库的专用 MySQL 容器。

```bash
cp acceptance/g01-g14/config.example.json acceptance/g01-g14/config.local.json
chmod 600 acceptance/g01-g14/config.local.json
docker ps --format 'table {{.Names}}\t{{.Image}}\t{{.Ports}}'
# 编辑 config.local.json：入口、容器名、账号密码及负载参数。
# 当前融合 Compose 的业务分库是 commerce 和 room，不是旧版 live 库。
```

`users[0]` 是功能账号 A，也是新测试房间的主播；`users[1]` 是功能账号 B；其余账号仅供 k6。保持各账号互不相同。默认 2 VU 需要 2 个压测账号；若用 5 VU，配置中需要至少 7 个账号（A、B、5 个压测账号）。`roomID=0` 时 prepare 会创建房间并写回本地配置；已有专用房间则填其 ID，且必须归 A 所有。

```bash
node frontend/next-app/acceptance/support.mjs prepare
```

prepare 先登录；仅当登录返回 401 时尝试注册，既有账号密码错误会明确失败。它将测试钱包补足到 `creditTarget`（每次充值上限 100000000），不会直接改钱包 SQL；开发充值接口关闭时失败。发生网络错误不盲目重试写入，应先核对余额再决定重跑。

随后用账号 A 在统一页面打开 prepare 输出的房间地址，按现有 OBS 流程推流并点击「开始直播」。**prepare 不绕过媒体校验、不伪造 LIVING 状态**。确认页面可进入房间、所选礼物可用、房间详情已投影为 LIVING，再执行后续步骤。

如果重复执行最终停播后的验收，把本地配置的 roomID 改回 0，重新 prepare 新房间，再推流开播。充值和注册数据只保留在本地配置对应的验收环境中。

## 2. G14 检查和已有分层回归

```bash
make check
# 含两套 Go 测试、前端 10 个请求测试、类型检查、Lint、全量 npm audit、正式构建。

cd frontend/next-app
npm run audit:prod
npx playwright install --with-deps chromium
E2E_PRODUCTION=1 npm run test:e2e
cd ../..
```

最后一个命令运行原有 21 个分层测试，业务上游是模拟，属于兼容性回归。它不能替代下一节新增的真实链路测试。

**本机浏览器依赖注意事项：**2026-11-28 首次真实验收的 13 项失败均发生在 Chromium 启动时，缺少 `libnspr4.so` 等动态库，没有执行到业务步骤。2026-11-29 复验时已将依赖恢复到用户缓存目录；如果正常安装系统依赖尚未完成，在运行任何 Playwright 命令前，于同一终端执行：

```bash
export LD_LIBRARY_PATH="$HOME/.cache/lumiflow-playwright-deps/root/usr/lib/x86_64-linux-gnu"
```

此路径必须实际存在，重新打开终端需重新设置；旧版 `/tmp` 目录可能随系统重启被清理。其他机器应使用上面的 `playwright install --with-deps chromium` 安装浏览器及系统依赖。仅安装浏览器文件不能补齐 Linux 动态库。

## 3. 真实链路功能验收

```bash
cd frontend/next-app
npx playwright test --config=acceptance.config.ts
cd ../..
```

预期执行 **12 个用例，0 失败、0 跳过**。配置只连接已有系统；不启动 Next 服务，不访问任何 `/__test/*` 模拟接口。缺少数据库、钱包余额或 LIVING 房间会失败，不会自动 SKIP。

| 用例                                 | 故障/步骤                                      | 关键通过条件                                                                               |
| ------------------------------------ | ---------------------------------------------- | ------------------------------------------------------------------------------------------ |
| A01                                  | 真实登录、换账号、退出                         | Cookie 为 HttpOnly，正文无 token，身份桥接和钱包读取正确，退出后 /me 为 401                |
| A02                                  | 真实提交后两次丢响应，刷新重试，再主动送一笔   | 原键恢复为同一订单；SQL 订单/流水/Outbox 各 1，UI 和 SQL 余额只扣一次；主动再送才变成 2 笔 |
| A03                                  | 两个真实标签页同时确认                         | Web Locks 使一页确认、另一页观察完成；原键不变、两页记录清除、仅一单一扣                   |
| A04                                  | 旧页面保留 A 的意图，Cookie 切到 B             | 真实 Commerce 返回 409 GIFT_USER_CHANGED；B 的余额/订单不变，A 的记录保留，切回 A 可确认   |
| A05                                  | 同一个键改为 count=2                           | 409 IDEMPOTENCY_CONFLICT；原 count=1 的意图仍可恢复，不新增扣款                            |
| A06-write/read/corrupt/locks（4 项） | 写失败、读失败、损坏记录、缺少 Web Locks       | 明确提示并阻止送礼；没有送礼 POST，真实余额和订单数不变                                    |
| A07                                  | 已提交后在专用 MySQL 将所选礼物 status 改为 0  | 刷新后目录中无该礼物，但原键仍能重放；订单/流水/Outbox 各 1；finally 恢复 status=1         |
| A09                                  | 真实订单成功后，在浏览器侧阻断钱包读取         | 明确显示送礼成功，暂停新礼物，清除待确认意图；SQL 仅一笔扣款                               |
| A10                                  | 已真实提交，向浏览器延迟返回超过真实 15 秒超时 | 原记录保留，原键重试恢复，SQL 仅一单一扣                                                   |

丢响应注入使用 Playwright `route.fetch()` 先调用真实上游、检查成功订单，再对浏览器 abort；不是直接伪造成功订单，也不是在提交前阻止请求。它覆盖浏览器未收到成功结果的恢复行为，不模拟 TCP 的所有物理故障。钱包读取故障与响应延迟同样在浏览器边界注入；A07 则改实际测试目录。SQL 对账读取真实 commerce 分库，Outbox 包括已发布事件，不把 published 当成不存在。

报告在 `acceptance/g01-g14/reports/browser-main/` 下的 `browser-results.json`、`browser-html/` 和 `browser-artifacts/`。用例附件包含已提交的 requestID / orderNo 与 MySQL 对账结果；真实登录不录制网络 trace，避免把测试密码、Cookie 写入 trace。

## 4. k6 冒烟与并发负载

先使用默认小规模参数：2 VU，每 VU 20 次逻辑送礼，每次 3 个同键并发 POST。预期 **40 个订单、40 笔流水、40 条 Outbox**；Rose=100 时共扣 4000，每个压测账号扣 2000。每个 VU 独占账号；账号切换拒绝使用另一账号的 Cookie，身份不能伪造。

```bash
export G01_RUN_ID="g01-$(date +%Y%m%d%H%M%S)"
export G01_VUS=2
export G01_ITERATIONS=20
node frontend/next-app/acceptance/support.mjs before "$G01_RUN_ID"
g01_k6_exit=0
k6 run acceptance/g01-g14/gift-load.js || g01_k6_exit=$?
printf 'k6 exit = %s\n' "$g01_k6_exit"
# 无论 k6 成功还是失败，等它结束后都执行对账；不得与正在运行的 k6 并行。
node frontend/next-app/acceptance/support.mjs after "$G01_RUN_ID"
```

before 检查真实房间、目录、钱包预算和账号映射，保存不含 Cookie 的余额基线；重复 RUN_ID 或已存在 baseline 文件会拒绝覆盖。k6 setup 重新通过 BFF 登录，并核对真实身份与余额仍匹配基线。**每次重跑都生成新 RUN_ID；不要在失败后重新使用原 RUN_ID 发新负载。**

每个迭代依次执行同键并发、不同数量冲突、错账号拒绝、钱包/房间读取。每次新的逻辑迭代用新键；同一次并发严格要求同一订单号、恰好一个 idempotent_replay=false，其余为 true。409 仅在对应负向请求上列为预期 HTTP 状态，仍核对具体业务错误码；429、5xx、网络错误均计入失败，不靠排除错误获得通过。

默认门槛：checks=100%、账目/订单不变量错误为 0、429 为 0、完整完成所有迭代、业务成功率 ≥99.9%、load 阶段非预期 HTTP 失败率 <0.1%、P95 <300ms、P99 <1000ms。钱包和幂等错误必须为 0；延迟门槛是本阶段候选目标，可在运行前用 G01_P95_MS / G01_P99_MS 明确调整并随结果记录，不应在看到失败后降低目标。

通过冒烟后可使用 5 VU ×100 次（先给本地配置补足 5 个独立压测账号，再 prepare）：

```bash
export G01_RUN_ID="g01-$(date +%Y%m%d%H%M%S)"
export G01_VUS=5
export G01_ITERATIONS=100
node frontend/next-app/acceptance/support.mjs before "$G01_RUN_ID"
g01_k6_exit=0
k6 run acceptance/g01-g14/gift-load.js || g01_k6_exit=$?
printf 'k6 exit = %s\n' "$g01_k6_exit"
node frontend/next-app/acceptance/support.mjs after "$G01_RUN_ID"
```

该档预期 500 个订单。`paceSeconds` 至少 0.5，默认 1；`copies` 为 2～8；maxDuration 默认 10m，超时导致未完成迭代会失败。不要为测试升高而关闭限流；若遇到 G05 已知的共享 IP 限流问题，保留 429 证据并判该档未通过。

结果文件（均位于 reports）：

- `RUN_ID-before.json`：真实余额/订单数基线、用户 ID、价格、负载计划，不含密码/令牌。
- `RUN_ID-k6-summary.json`：指标、阈值结果和 checks，刻意不导出含 Cookie 的 setup data。
- `RUN_ID-observed.json`：对账时实际订单、流水/Outbox 数及所有负载账号余额；即使阈值失败也先保存此证据。
- `RUN_ID-audit.json`：只有阈值、完成次数、每用户订单数、订单/流水/Outbox 1:1:1、参数、余额增量全部通过才生成 passed=true。重新对账前会移除旧的 PASS 文件，避免沿用上次结果。

after 退出非 0 时视为未通过。即使 HTTP 全成功，数据库多扣、少单、多流水、多 Outbox 或余额不符也会失败。Outbox 发布/消费时延和长时间容量不由本脚本证明。

对账既按订单逐笔核对，也核对每用户 GIFT 流水总增量及全库 GIFT_ORDER Outbox 总增量，以发现孤立流水/事件。因此验收栈必须独占，运行期间不能有其他用户送礼或清理历史 Outbox。

## 5. 最后执行停播验收

在功能和压测全部结束后执行：

```bash
cd frontend/next-app
G01_STOP_ONLY=1 npx playwright test --config=acceptance.config.ts
cd ../..
```

预期 1/1：真实提交后丢响应，使用房主 A 调用真实 stop API；等待 Query 投影为 CLOSED，再刷新页面，通过恢复入口确认原单，SQL 仍为一单一扣。此步骤会关闭测试房间；需要新房间再重新压测。

两次 Playwright 执行共 12+1 个用例，分别写入 `reports/browser-main/` 和 `reports/browser-stop/`，报告不会互相覆盖。可以分别查看：

```bash
cd frontend/next-app
npx playwright show-report ../../acceptance/g01-g14/reports/browser-main/browser-html
npx playwright show-report ../../acceptance/g01-g14/reports/browser-stop/browser-html
```

如果 A07 被强制终止，先确认只在专用验收栈操作，再恢复所选礼物上架：

```bash
node --input-type=module -e 'import {config,giftStatus} from "./frontend/next-app/acceptance/support.mjs"; giftStatus(config(),1)'
```

## 6. 验收判断和反馈

必须同时满足：G14 全量及生产审计为 0、构建通过；原分层回归通过；真实功能 12+1 全通过；每个声明通过的 k6 档位退出 0 且 after 对账退出 0。任一环节跳过、失败或只有 HTTP 成功，都不能标记本阶段已验收。真实 OAuth Provider、全部漏洞攻击复现、全平台容量和部署恢复不包含在本包结论中。

反馈下面内容即可；不要发送 config.local.json 或会话 Cookie：

```text
候选提交/工作区说明、测试时间、CPU/内存、Docker/Node/k6 版本：
make check / 生产依赖审计结果：
原分层 21 项结果：
真实功能 browser-main 12 项结果：
G01_RUN_ID、VU、iterations、copies、paceSeconds、延迟门槛：
k6 退出码和 summary；after 退出码、observed 与 audit：
browser-stop A08 结果：
失败日志和对应报告（如有）：
```

脚本接口参考：[k6 batch](https://grafana.com/docs/k6/latest/javascript-api/k6-http/batch/)、[Cookie](https://grafana.com/docs/k6/latest/using-k6/cookies/)、[阈值](https://grafana.com/docs/k6/latest/using-k6/thresholds/)、[自定义汇总](https://grafana.com/docs/k6/latest/results-output/end-of-test/custom-summary/)。

## 7. 本轮实际执行结果（2026-11-28）

北京时间约 20:25～20:30，代理使用现有正式容器和真实数据库，按顺序执行：根级检查 → 生产依赖审计 → 原生产模式回归 → 常规真实链路 → k6 baseline/run/after → 最终真实停播。以上命令退出码均为 0。

| 检查 | 本轮结果 |
| --- | --- |
| `make check` / `npm run audit:prod` | 通过；全量及生产依赖审计均为 0 |
| 原生产模式回归 | 21/21，通过，36.9 秒 |
| 真实常规用例 | 12/12，通过，42.1 秒 |
| k6 `g01-20261128202814` | 2 VU ×20 次，320/320 检查通过，P95=52.35ms，P95/P99 阈值通过 |
| 真实 MySQL 对账 | 40 单、40 笔流水、40 条 Outbox；两个压测账号各扣 2000，余额均为 96000 |
| 最终停播 | 1/1，通过，4.3 秒；房间 16 已关闭，原订单恢复成功；礼物 1 已恢复上架 |

本轮修正了 A02 的余额显示断言：页面使用“10万”等紧凑格式，测试现按同样格式匹配；SQL 精确账务核验保留。业务代码和配置凭据未改动。首次失败主要受浏览器动态库缺失阻断，旧报告保存在 `reports/history-20261128-202528/`。

当前 `reports/browser-main/`、`reports/browser-stop/` 是本轮通过报告；k6 原始数据为 `reports/g01-20261128202814-*.json`。命令日志、原分层回归报告和含源码哈希/运行镜像 ID 的清单保存在 `reports/execution-20261128-202528/`。

当前测试房间已关闭，重新执行时需按第 1 节准备新房间并正常推流开播。本轮仅执行默认并发冒烟，未执行 5 VU 扩展档或生产容量验收；代码未提交，镜像未发布。
