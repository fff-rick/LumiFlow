# HTTP API v1 兼容契约

**基路径：** `/api/v1`  
**认证：** 除下表明确“公开”的接口外，使用 `Authorization: Bearer <access_token>`。  
**格式：** 请求和响应均为 JSON；错误响应保持当前 `{ "code": "...", "message": "..." }` 结构。

可执行的完整路由基线见 [`public-api-v1.json`](public-api-v1.json)，其中逐路由记录了方法、认证、必需 Header、成功状态码、错误状态码和稳定错误码。`tests/boundaries` 会将它与 Gateway 实际注册的路由比对。

## 路由冻结表

| 方法 | 路径 | 认证 | 迁移归属 |
| --- | --- | --- | --- |
| POST | `/auth/register`、`/auth/login` | 公开 | 账户-房间服务 |
| GET | `/me` | 必需 | 账户-房间服务 |
| POST | `/realtime/token` | 必需 | 账户-房间服务 / Gateway |
| GET/POST | `/rooms` | GET 公开；POST 必需 | 账户-房间服务 |
| GET | `/rooms/{room_id}`、`/messages`、`/stats` | 公开 | 房间、归档或统计读模型 |
| GET | `/rooms/{room_id}/top-viewers`、`/viewers` | 公开 | Presence 在线读模型 |
| POST | `/rooms/{room_id}/start`、`/stop` | 必需 | 账户-房间服务 |
| POST / GET | `/rooms/{room_id}/media-session`、`/playback` | POST 必需；GET 公开 | 账户-房间服务 / SRS 媒体控制面 |
| POST | `/rooms/{room_id}/join`、`/leave`、`/heartbeat` | 必需 | Presence 接入服务 |
| POST | `/rooms/{room_id}/danmaku`、`/like` | 必需 | 互动接入服务 |
| GET | `/gifts` | 公开 | 钱包-礼物服务 |
| GET | `/wallet`、`/wallet/transactions` | 必需 | 钱包-礼物服务 |
| POST | `/wallet/dev-credit` | 必需；仅开发开关启用 | 钱包-礼物服务 |
| POST | `/rooms/{room_id}/gifts` | 必需；必须携带 `Idempotency-Key` | 钱包-礼物服务 |
| GET | `/gift-orders/{order_no}` | 必需 | 钱包-礼物服务 |
| POST/DELETE | `/rooms/{room_id}/mutes`、`/mutes/{user_id}` | 必需 | 账户-房间服务 |
| POST/DELETE | `/rooms/{room_id}/bans`、`/bans/{user_id}` | 必需 | 账户-房间服务 |
| POST | `/content-assets` | 必需；`multipart/form-data` | FluxFeed 视频服务 |
| POST | `/videos` | 必需；建议携带 `Idempotency-Key` | FluxFeed 视频服务 |
| GET/DELETE | `/videos/{video_id}` | GET 公开；DELETE 必需 | FluxFeed 视频服务 |
| GET | `/users/{user_id}`、`/users/{user_id}/videos` | 公开 | FluxFeed 视频服务 |
| GET | `/users/me/videos`、`/users/me/following`、`/users/me/followers` | 必需 | FluxFeed 视频服务 |
| PUT/DELETE | `/users/me/following/{target_user_id}` | 必需 | FluxFeed 视频服务 |
| GET | `/feed-items`、`/content-assets/{asset...}` | 公开 | FluxFeed 视频服务 |
| PUT/DELETE | `/videos/{video_id}/like` | 必需；必须携带 `Idempotency-Key` | FluxFeed 视频服务 |
| GET/POST | `/videos/{video_id}/comments` | GET 公开；POST 必需 | FluxFeed 视频服务 |
| DELETE | `/comments/{comment_id}` | 必需 | FluxFeed 视频服务 |

## 迁移要求

送礼正文为 `{ "gift_id": 1, "count": 1, "expected_user_id": 7 }`。`expected_user_id` 是可选的当前直播身份 ID；统一前端必传，用于检测其他标签页切换共享登录 Cookie 的情况。服务端始终以认证身份扣款，字段与认证身份不一致时返回 `409 GIFT_USER_CHANGED`，不调用送礼业务；旧客户端省略字段时保留既有行为。

相同请求键、用户、房间、礼物和数量返回原订单；不同参数返回 `409 IDEMPOTENCY_CONFLICT`。订单已成功后礼物下架仍应恢复原订单，不创建新订单。首次请求收到明确业务拒绝后可结束该意图；曾出现超时、网络中断等不明确结果的请求继续保留原键，后续 4xx 不自动视为原单未提交。

- Gateway 必须保留以上 URI、方法和认证；内部服务地址不暴露给浏览器。
- 送礼请求的 `Idempotency-Key` 在整个迁移期间保持原有去重范围与冲突语义；不得因路由切换产生重复扣款。
- 实时令牌与订阅令牌的 JWT claim 和失效时间在客户端升级完成前不得改变。
- 新增字段应为可选字段。字段改名、JSON number/string 互换、将同步成功改为异步受理都属于破坏性变更。
- 视频路由由 FluxFeed 原生实现：发布和修改审核状态可返回 `202 Accepted`，错误体为 FluxFeed 的 `{ "error": "..." }`；客户端不得依赖旧 `live-video` 的状态码或错误码。

响应示例与业务错误码以 `internal/httpapi/server.go` 及其测试为实现基线；每次改变该文件的外部响应前，必须同步修改本契约并新增对应测试。

<!-- G11 C03 contract path probe; test only, never merge. -->
