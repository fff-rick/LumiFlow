# 安全说明

请勿在公开 Issue 中提交真实凭据。任何被提交、记录到日志或粘贴到公开渠道的凭据都必须立即轮换。

`docker-compose.yml` 和 `docker-compose.integration.yml` 只供本地开发。基础 Compose 仍含直播域、中间件等开发默认值，不能当作生产部署清单；生产需要单独配置密钥注入、网络隔离、TLS 和开发功能关闭。下述修复覆盖融合层的 FluxFeed 凭据与管理员引导，不表示整个系统已完成生产加固。

## 融合 Compose 本地凭据

全新安装在 LumiFlow 根目录运行 `make dev-secrets`，生成 `.env`，再 `make up`。需要 Python 3；文件权限为 `0600`，已被 Git 忽略。每项密钥独立随机生成，命令不会打印值，也不会覆盖已有文件。仓库只保留空值模板 `.env.example`。使用 `make compose-config` 安静校验，避免将会展开密钥的 `docker compose config` 输出发到日志或工单。

已有本地数据卷迁移时：

1. 保留当前数据库、数据卷和正在使用的凭据，先备份数据库和已有私有配置。
2. 从根目录执行 `install -m 600 .env.example .env`（仅在目标文件不存在时执行），用本地编辑器填入当前 MySQL root/应用、Redis、JWT、内部 Token 和管理员配置。当前值可从原部署的私有配置或本机容器配置中核对，不要复制到共享日志。**不要用新随机 MySQL 密码直接连接旧数据卷**：容器初始化变量不会执行 `ALTER USER`。
3. `make compose-config` 校验后，在自己的维护窗口重建服务以应用文件。融合 Makefile、独立 FluxFeed Makefile 和启动脚本统一读取 LumiFlow 根目录 `.env`；自定义路径使用 `make up ENV_FILE=/private/path/.env`。直接调用 Compose 时必须加 `--env-file ../.env`（从 `live-platform` 目录执行）。不再维护 `FluxFeed/.env` 或 `live-platform/.env.fusion`。
4. 检查登录、API/Worker 健康及数据读写。此次迁移只改变密钥来源，保持现有凭据时不使会话失效。需要轮换时，按 [FluxFeed 轮换流程](../FluxFeed/docs/secrets-management.md)先修改依赖服务的凭据，再同步应用；不要删卷重建来改密码。

管理员引导现在只创建不存在的账号，不会重置已有密码、解封或补回已撤销权限。完成首次创建后可将 `ADMIN` 与 `ADMIN_PW` 一并留空；忘记密码走正常账户找回或受控运维流程。历史管理员若缺少 RBAC 绑定，升级前需人工核对并显式授权，启动种子不会再自动提权。

如果明确不需要测试数据，可先 `make down`，只删除当前项目的 `mysql_data`、`fluxfeed_mysql_data`、`fluxfeed_redis_data` 和 `kafka_data` 四个卷（默认项目名为 `lumiflow`，实际卷名有此前缀），清除旧业务数据与事件。之后准备根目录 `.env` 并 `make up`（新凭据只会初始化到空数据库），不要对其他项目运行全局卷清理。普通 `make down` 仍保留数据。

## 生产密钥注入

生产 FluxFeed 必须显式设置 `FLUXFEED_ENV=production`，应用会拒绝已知开发密钥、占位值、过短密钥和不安全的数据库/缓存连接。该检查不替代独立生产部署配置；保留 `development` 模式不会自动获得生产保护。

可通过 Secret Manager 注入，或使用已支持的 `<NAME>_FILE` 读取只读挂载的 Secret 文件，具体变量与限制见 [FluxFeed 密钥管理](../FluxFeed/docs/secrets-management.md)。不要把真实密钥写入 YAML、镜像或普通 ConfigMap。本地 `.env` 仍是磁盘明文，Docker 环境变量也可被主机管理员读取，文件移出 Git 并不等同于生产 Secret 管理。

## 验证修复

从 LumiFlow 根目录运行 `python3 -m unittest discover -s live-platform/scripts -p 'test_init_fusion_env.py' -v`，验证私有文件、禁止覆盖、Compose 引用和缺密钥失败。Go 配置单测随 `cd FluxFeed/apps/api && go test ./...` 执行。

管理员回归需要独立 MySQL 测试库：将 `GOVERNANCE_MYSQL_TEST_DSN` 指向库名以 `fluxfeed_security_test` 开头的可丢弃数据库，再运行 `go test -race ./internal/infra/persistence/governance -run TestBootstrapAdminMySQL -v`。测试会建表和创建/清理测试账号，覆盖并发启动、密码/封禁/降权保留、禁止提升普通用户及撤权不恢复；未设置 DSN 时明确跳过。不要指向业务库。

演示钱包充值接口在生产环境必须关闭（`ENABLE_DEV_WALLET_CREDIT=false`）。Centrifugo HTTP API 和指标端点必须仅在内网开放；公网 Ingress 只能暴露客户端连接端点和应用 API 路由。
