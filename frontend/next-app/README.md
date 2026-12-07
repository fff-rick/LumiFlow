# LumiFlow 前端

## 统一启动

```bash
cd /home/xin/work/LumiFlow
make up
```

页面默认访问 `http://127.0.0.1:8080`。Next.js BFF 通过 `http://live-api:8080` 访问内部网关；SRS 另外公开 `1935/TCP` 给 OBS、`1985/TCP` 给 WHEP 信令、`8000/UDP` 给 WebRTC 媒体，并通过 `8085/TCP` 提供 720p/360p 自适应 HLS。结束直播后，MP4 由独立进程限速上传到本地 MinIO，并通过 `9000/TCP` 回放。

常用命令：

```bash
make ports
make logs
make down
make check
```

`LUMIFLOW_API_ORIGIN` 只被 Next 服务端的 BFF 路由使用，不会暴露给浏览器。直播页在本机通过 `ws://127.0.0.1:8000/connection/websocket` 连接 Centrifugo，非本机部署使用当前站点同源 WebSocket 入口。`.env.example` 仅用于脱离融合 Compose 的本地 `npm run dev` 调试；正常运行新系统不需要复制它。

## 送礼结果恢复

送礼前按账号和房间把业务意图与请求键保存到 localStorage，不保存登录令牌。网络中断后使用「重试确认上一笔礼物」，刷新、余额不足、直播结束或礼物下架都不影响原请求的确认入口；确认后从钱包接口刷新余额。每个账号在同一房间先确认上一笔，再主动赠送下一笔。

多标签页使用 Web Locks 协调同一条记录，账号切换由服务端的 `expected_user_id` 校验保护。浏览器必须支持 Web Locks，并运行在 HTTPS 或 localhost 安全上下文；存储或锁不可用时暂停新送礼。确认前保留站点数据，已有不明确结果后收到 4xx 仍保留原请求，直到恢复原订单或人工核对。

`npm test` 使用 Node 内置测试和已有 TypeScript 编译器，覆盖提交后丢响应、刷新恢复、并行确认、账号隔离、错误分类和存储故障。根级 `make check` 已包含此测试。真实 MySQL 回归在 `live-platform` 执行：

```bash
# GIFT_TEST_MYSQL_DSN 指向专用测试 MySQL，账号需有 CREATE/DROP DATABASE 权限。
# 测试自行创建并清理唯一测试库，不修改 DSN 中的既有数据库。
go test ./internal/gift -run TestMySQLGiftRecoveryAndConcurrentRetries -count=1 -v
```

端到端回归使用 Playwright，包含真实 Chromium 的 13 个送礼场景，以及登录/注册/OAuth 会话、重定向、视频 Range、流式与压缩代理的 8 个 BFF 场景：

```bash
cd frontend/next-app # 从仓库根目录执行
npm ci
npx playwright install --with-deps chromium
npm run test:e2e
# 使用正式构建生成的 standalone 服务运行同一组回归：
npm run build
E2E_PRODUCTION=1 npm run test:e2e
```

测试自行启动仅监听本机的 Next 服务（18180）和模拟业务上游（18181），这两个端口需空闲；不连接现有业务服务。默认使用开发模式，`E2E_PRODUCTION=1` 使用 `.next/standalone/server.js` 并自动复制静态资源。登录使用真实 BFF 的 HttpOnly Cookie，订单和流水由上游替身模拟；真实 Commerce/MySQL 的扣款正确性由上述 Go 集成测试单独验证。原始结果写入 `test-results/e2e-results.json`，失败时保留截图和 trace，产物不提交。`make check` 包含请求模块测试和全量依赖审计，浏览器与 MySQL 测试需单独运行。

Next.js 与 `eslint-config-next` 固定为 `16.4.6`，正式及测试配置保留 `experimental.agentUpgrade: "security"`；已移除测试进程中关闭升级交互的覆盖。`npm run audit` 审计全部依赖，`npm run audit:prod` 仅审计生产依赖；截至 2026-11-28，两者告警均为 0。开发工具修复通过更新锁文件中的 shadcn、TypeScript ESLint 等依赖完成，干净安装请使用 `npm ci`。执行结果与证据边界见[路线图第 10～12 节](../../docs/生产级差距评估与升级路线图.md)。

新增的[本阶段真实链路验收与 k6 压测包](../../acceptance/g01-g14/README.md) 使用独立的 `acceptance.config.ts`，连接已启动的真实统一入口并查询实际 commerce/room 数据库。按说明执行 12 项常规用例、k6 压测及 SQL 对账，最后单独执行停播用例；2026-11-28 已完成真实 12+1 项及默认 k6/MySQL 对账验收，结果见路线图第 14 节；这组验收使用独立配置运行。

## OBS + WHEP / HLS 直播

1. 主播打开自己的直播间，点击「生成推流凭证」。
2. OBS 选择“自定义”服务，分别填入页面显示的服务器和推流码。
3. OBS 使用 H.264 视频编码并开始推流；页面媒体状态变为 `PUBLISHING` 后点击「开始直播」。
4. 观众打开同一直播间，默认通过 WHEP 低延迟播放；网络波动时可点击播放器右上角「自适应」，切换到 720p/360p HLS。
5. 结束直播并在 OBS 停止推流后，SRS 会封装 MP4；归档完成并校验对象大小后，直播页自动显示对象存储中的录像片段。

主播临时断流后可以直接在 OBS 中重新开始推流；每次断流会形成独立录像片段。确认不再重连时，点击直播间里的「结束直播」，再停止 OBS 推流。本地融合环境可运行 `make -C live-platform smoke-srs-media`，自动验证 RTMP 推流、SRS 状态回调、WHEP 协商、720p/360p HLS、S3 归档回放和停播闭环。

跨设备测试时，启动前先设置 `SRS_CANDIDATE=<宿主机局域网 IP>`，同时将 `MEDIA_RTMP_SERVER_URL`、`MEDIA_WHEP_BASE_URL`、`MEDIA_HLS_BASE_URL` 和 `MEDIA_RECORDING_ARCHIVE_BASE_URL` 配成客户端可访问地址。HLS 与录像基地址都可以配置为对应 CDN 域名。HTTPS 页面必须通过 HTTPS 反向代理暴露 WHEP、HLS 与录像文件，避免浏览器拦截混合内容。

<!-- G11 C03 frontend path probe; test only, never merge. -->
