# FluxFeed 密钥管理与轮换

## 原则

- 仓库、镜像和普通 ConfigMap 不保存真实密钥。
- 融合 Compose、独立 FluxFeed 和本机启动脚本统一读取 LumiFlow 根目录 `.env`；该文件已被 Git 忽略。
- Kubernetes 只引用预先创建的 `fluxfeed-secrets`，`apps/deploy.yaml` 不创建 Secret。
- 生产启动必须设置 `FLUXFEED_ENV=production`。JWT/内部 Token 至少 32 字节，数据库/Redis/Kafka/RabbitMQ 密码至少 16 字节，并拒绝已知开发值及 `GENERATE_*`、`REPLACE_*` 等占位值；管理员引导密码为 16–72 字节且不能使用开发账号。应用同时拒绝 root 数据库账号、RabbitMQ guest 账号以及未启用 TLS 的外部依赖。长度和已知默认值检查不等于密码强度评估，请独立随机生成。
- 生产秘密应优先由云 Secret Manager、External Secrets Operator 或密封 Secret 系统管理；手工创建仅适合初次验证。

## 本地 Docker Compose

```bash
# 从 LumiFlow 根目录执行
make dev-secrets
```

唯一的 `.env` 已生成，随后从 LumiFlow 根目录启动融合环境；若需要独立 FluxFeed，可运行 `make -C FluxFeed up`：

```bash
make up
```

不要把 `.env` 加入 Git，也不要在工单、聊天记录或构建日志中粘贴其内容。

融合 Compose 的新安装使用 LumiFlow 根目录 `make dev-secrets`，已有数据卷的迁移步骤见 [live-platform 安全说明](../../live-platform/SECURITY.md)。生成文件只用于本地，不能直接拿来替换旧数据库的服务端密码。

## 挂载 Secret 文件

FluxFeed API 与 Worker 支持以下变量的 `_FILE` 形式：`FLUXFEED_JWT_SECRET`、`FLUXFEED_INTERNAL_TOKEN`、`ADMIN_PW`、`FLUXFEED_DATABASE_PASSWORD`、`FLUXFEED_REDIS_PASSWORD`、`FLUXFEED_KAFKA_PASSWORD`、`FLUXFEED_RABBITMQ_URL`、`FLUXFEED_SMTP_PASSWORD`、`FLUXFEED_GOOGLE_CLIENT_SECRET`、`FLUXFEED_GITHUB_CLIENT_SECRET`。

例如通过生产部署清单只读挂载 Secret 到 `/run/secrets/fluxfeed_jwt`，并设置 `FLUXFEED_JWT_SECRET_FILE=/run/secrets/fluxfeed_jwt`。必须移除原 `FLUXFEED_JWT_SECRET`，不能同时配置（即使值为空）；文件不存在、不可读或去除首尾空白后为空时启动失败，错误不包含密钥内容。这是应用实现的读取逻辑，不能假定其他容器也支持 `_FILE`；当前开发 Compose 仍采用环境变量注入，需要单独的生产清单接入挂载文件。

`ADMIN`/`ADMIN_PW`（或 `ADMIN_PW_FILE`）只创建新账号，不覆盖已有密码或权限。首次创建后移除两者即可关闭引导；普通改密走账户流程，不通过改环境变量后重启。允许的运行模式为 `development`、`test`、`performance`、`production`（空值沿用开发兼容行为），未知值会拒绝启动，避免误写 `prod` 绕过生产校验。

## Kubernetes

部署清单要求命名空间中已经存在 `fluxfeed-secrets`，包含以下键：

| 键 | 用途 |
| --- | --- |
| `mysql-root-password` | MySQL 初始化管理密码 |
| `mysql-user` | 应用数据库账号，不能为 root |
| `mysql-password` | 应用数据库密码 |
| `redis-password` | Redis 认证密码 |
| `rabbitmq-user` | RabbitMQ 非 guest 账号 |
| `rabbitmq-password` | RabbitMQ 密码 |
| `rabbitmq-url` | 带认证信息的完整 AMQP URL |
| `jwt-secret` | JWT 签名密钥，至少 32 字符 |
| `internal-token` | 内部接口 Token，至少 32 字符 |

首次验证可以从受保护的终端执行以下命令。生产环境应由 Secret Manager 同步这些键：

```bash
kubectl create namespace fluxfeed --dry-run=client -o yaml | kubectl apply -f -
kubectl -n fluxfeed create secret generic fluxfeed-secrets \
  --from-literal=mysql-root-password="$MYSQL_ROOT_PASSWORD" \
  --from-literal=mysql-user="$MYSQL_USER" \
  --from-literal=mysql-password="$MYSQL_PASSWORD" \
  --from-literal=redis-password="$REDIS_PASSWORD" \
  --from-literal=rabbitmq-user="$RABBITMQ_USER" \
  --from-literal=rabbitmq-password="$RABBITMQ_PASSWORD" \
  --from-literal=rabbitmq-url="$RABBITMQ_URL" \
  --from-literal=jwt-secret="$JWT_SECRET" \
  --from-literal=internal-token="$INTERNAL_TOKEN"
kubectl apply -f apps/deploy.yaml
```

命令所引用的环境变量应由密码管理器临时注入，不应写入 shell 历史或仓库脚本。

## 生产连接加密

应用支持以下安全连接配置：

- MySQL：`FLUXFEED_DATABASE_TLS=true` 或驱动支持的已注册 TLS 配置名；
- Redis：`FLUXFEED_REDIS_TLS=true`，可选 `FLUXFEED_REDIS_TLS_SERVER_NAME`；
- Kafka：`FLUXFEED_KAFKA_USERNAME`、`FLUXFEED_KAFKA_PASSWORD`、`FLUXFEED_KAFKA_TLS=true`；
- RabbitMQ：使用 `amqps://` URL；
- OpenTelemetry：生产环境不要设置 `OTEL_EXPORTER_OTLP_INSECURE=true`。

仓库中的 Compose 和 `apps/deploy.yaml` 单机中间件明确使用 `development` 模式，仅用于开发与验证。跨节点生产部署应改用提供 TLS 的托管服务或挂载受信任证书的集群配置，并显式设置 `FLUXFEED_ENV=production`；缺少 TLS 时应用会拒绝启动。

## 轮换流程

### JWT 密钥

当前 JWT 实现只支持一个有效签名密钥，因此轮换会使已有访问令牌失效。访问令牌有效期为 15 分钟，推荐流程：

1. 选择低流量窗口并发布通知；
2. 在 Secret Manager 中生成并更新新密钥；
3. 滚动重启 API；
4. 确认登录和鉴权指标正常；
5. 观察至少一个旧 Token TTL 后关闭事件。

需要无感轮换时，再引入带 `kid` 的双密钥验证窗口。

### 内部 Token

当前实现同样只支持单 Token。轮换时先停止或协调内部调用方，再更新 Secret 并滚动重启调用方和 API。需要零停机轮换时，再扩展为新旧 Token 短期并存。

### 数据库、Redis 和 RabbitMQ

1. 在服务端创建新凭据，暂时保留旧凭据；
2. 更新 Secret Manager；
3. 滚动重启 API 和 Worker；
4. 验证健康检查、错误率、Kafka/Outbox 积压及业务读写；
5. 撤销旧凭据；
6. 记录轮换人、时间、影响范围和验证结果。

## 泄露应急

1. 立即吊销或替换泄露凭据，不等待代码发布；
2. 检查访问日志、审计日志和异常数据变更；
3. 如果进入 Git 历史，使用 `git filter-repo` 等工具清理，并通知所有协作者重新同步；
4. 仅清理 Git 历史不能恢复安全性，所有受影响凭据必须先轮换；
5. 记录事故时间线、影响范围、处置结果和防复发措施。
