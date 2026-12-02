# Kafka 事件 v1 契约

## 通用 envelope

```json
{
  "event_id": "01J...",
  "event_type": "gift.sent",
  "version": 1,
  "producer": "live-identity",
  "aggregate_type": "ROOM",
  "aggregate_id": "10001",
  "aggregate_version": 42,
  "room_id": 10001,
  "created_at": "2026-08-24T12:00:00.000Z",
  "trace": { "traceparent": "00-..." },
  "payload": {}
}
```

所有事件必填 `event_id`、`event_type`、`created_at` 和 `payload`。房间互动事件额外要求 `room_id`；投影事件额外要求 `version`、`producer`、`aggregate_type`、`aggregate_id` 和单调递增的 `aggregate_version`。`trace` 可选，只用于上下文传播。消息 key 是 Kafka 分区键，未编码在 envelope 中。

## 已发布事件

| Topic（默认） | `event_type` | 生产者 | 消费者 | key | 语义 |
| --- | --- | --- | --- | --- |
| `live.danmaku.v1` | `danmaku.sent` | API / 后续互动接入服务 | 弹幕归档、Query 投影 | `room_id` | 弹幕接受后最佳努力归档；实时广播不依赖此消费。 |
| `live.gift.v1` | `gift.sent` | 钱包-礼物事务 Outbox | 礼物投递、Query 投影 | `room_id` | 已提交礼物订单的异步实时投递。 |
| `live.stats.v1` | `room.stats.updated` | Stats Worker | Query 投影 | `room_id` | 当前在线人数和累计点赞数快照。 |
| `live.identity.v1` | `identity.user.upserted` | Identity 事务 Outbox | Interaction、Commerce、Presence、Room、Query 投影 | `user_id` | 用户展示信息和启用状态。 |
| `live.room.v1` | `room.upserted` | Room 事务 Outbox | Interaction、Commerce、Presence、Query 投影 | `room_id` | 房间状态和基础准入信息。 |
| `live.governance.v1` | `room.governance.changed` | Room 事务 Outbox | Interaction、Commerce、Presence 投影 | `room_id` | 指定房间用户的完整禁言、封禁状态。 |

`gift.sent` payload：

```json
{
  "order_no": "GO...",
  "user_id": 10086,
  "anchor_id": 10001,
  "gift_id": 1,
  "gift_name": "Rose",
  "count": 1,
  "unit_price": 100,
  "total_amount": 100
}
```

`danmaku.sent` payload 与 HTTP 接受后的弹幕事件一致，至少包含 `message_id`、`room_id`、`user_id`、`nickname`、`content`、`created_at`。

`room.stats.updated` payload 至少包含非负的 `viewer_count` 和 `like_count`。它是可覆盖的当前快照，同一房间按 Kafka 分区顺序更新；Query 使用事件时间拒绝旧快照回写。

## 消费与故障规则

- Kafka 仅提供至少一次处理预期；消费者以 `(consumer_group, event_id)` 去重。
- 事件 payload 无法解析或违反契约时，消费者将其视为永久失败；必须先成功写入 `<source-topic>.dlq` 才能提交源 offset，禁止只记日志后丢弃。
- 消费者的临时处理失败按指数退避有限重试；默认重试 6 次，初始退避 1s、最大 10s，累计窗口约 35 秒以覆盖默认消费去重租约。耗尽后写入 DLQ，DLQ 成功后才提交源 offset。
- `gift.sent` 由事务 Outbox 发布。Kafka 不可用时，已提交的礼物订单仍正确存在，等待 Publisher 重试。
- 当前 `danmaku.sent` 为直接异步生产，Kafka 不可用时允许归档缺失但不得影响实时弹幕成功。迁移到需要可靠归档的业务要求时，必须先改为事务 Outbox。
- Stats Worker 在统计变化时同时发布 Centrifugo 和 `room.stats.updated`；Kafka 发布失败时保留本轮增量并重试，不推进已发布 viewer 检查点。
- 投影消费者按 Redis namespace 隔离写入权，保存 `aggregate_version`、`projected_at`、源 topic/partition/offset；重复或乱序事件不会覆盖较新状态。

## 演进方式

本版本不修改既有 `event_type` 字符串。未来的破坏性变更使用新的 event type、Topic 或两者，并至少经历：双发/双消费、数据比对、切流、保留窗口、下线旧版本。Schema Registry 只在跨仓库或多语言消费者出现且人工契约审查不再可承受时评估引入。

完整的 producer、consumer group、partition key、保留期、DLQ 和重放命令见 [Kafka 事件目录](event-catalog-v1.md)。
