# 模拟交易独立部署与停新手册

虚拟卡、模拟承运商和模拟售后仅允许 `SERVER_ENV=debug`。`production` 是 Go 业务入口构建标签。`pre` 与 `prod` 使用 [正式结算接口](API.md#正式结算渠道预留)，拒绝模拟部署声明；不得沿用调试数据库、商户或密钥。模拟人民币不可兑换。

## 本机 VS Code 调试

1. 选择 `MLC_GO Debug（主服务进程）`。在仓库外备份 `config/debug/trade.local.env`，此文件由本机管理，不进入 Git 和镜像。仅显式 `SERVER_ENV=debug` 时启动入口读取，进程环境与已有 `config/MLC.local.env` 优先。更改配置后先停止当前调试，再重新启动；仅刷新 Web 无法重新装配 Go 路由。
2. 新开发机在既有独立 debug 环境中准备上述文件，使用下方模板里的模拟声明、稳定 ID、3 个独立随机 32 字节十六进制密钥和 `MLC_TRADE_SIMULATION_ACCEPT_NEW=true`；旧钱包调试充值、旧 CNY 沙箱及旧商城模拟收款须同时关闭。JWT、API 签名、MFA 等公共配置继续使用本机已有值。不要把示例文件里的空密钥覆盖到现有配置中。
3. 先核对仅供开发、无正式资金的目标库已迁到 131 且 clean。新环境在该库的同一个 MySQL 客户端会话中执行 `SET @hg_deployment='<本机模拟部署标识>';` 和 `SOURCE deployments/trade/hg_debug_access.sql;`。该脚本将登记与超管三个菜单权限在同一事务中补齐；返回 `debug_registered=1` 才可继续，重复运行新增授权数应为 0。若 ID 不符，恢复本机原登记对应的配置，勿改写已有登记。
4. 登录后进入 **运维管理 → 商城**。有效全局超管可以查看虚拟银行卡管理、模拟承运商、模拟售后核对。权限仍受单条绑定限制。独立银行申请和批准权限不随菜单开放；店主操作仍须本店资格。模拟承运商权限包括登记模拟轨迹，操作前需核对有效运单。
5. 仅核验本机授权时，可设置 `SERVER_ENV=debug`、`MLC_CONFIG_DIR`（配置根目录绝对路径）及 `MLC_DEBUG_TRADE_CHECK_USER`（本人业务 ID），运行 `go test -tags production -count=1 -v -run '^TestHGSimDebugMenuAccess$' ./internal/modules/commerce/module`。该用例检查真实连接、装配和授权，不创建会话及业务单据。日常库不执行隔离压测脚本。

## 1. 配置与迁移

1. 为该阶段准备独立 MySQL、Redis、Kafka 和 Centrifugo，以及单独的 Web/API 入口与管理网。复用单体基础配置结构（`base/` 和 `<stage>/`），通过 `MLC_CONFIG_DIR` 选独占目录。核对其他模块生效的外部客户端与后台任务：对象存储、通知、采集、分析服务等用同一隔离环境资源，非演练所需的集成按现有开关关闭。业务监听由负载均衡或容器网络限制，管理 `/healthz`、`/readyz`、`/metrics` 仅开放给探针和监控。
2. 以 [`simulation.env.example`](../../deployments/trade/simulation.env.example) 为独占实例配置模板，初次保持 `MLC_TRADE_SIMULATION_ACCEPT_NEW=false`。从密钥管理注入独立 JWT、API 签名、MFA、PIN pepper、地址与物流密钥。Web `VITE_SIGN_SECRET` 与此部署的 `MLC_API_SIGN_SECRET` 一致；API 签名材料会进入前端构建，物流、地址、MFA、PIN 和 JWT 密钥留在对应服务。部署 ID 必须稳定，长度 16–64，字符为字母、数字、`_` 或 `-`；各阶段不能共用库或发布身份。
3. 合并/替换 `<stage>/kafka.yaml` 时参考 [`kafka.yaml.example`](../../deployments/trade/kafka.yaml.example)。必须填入独占 broker；`mlc.domain.events` 保留为首个业务 topic，模拟投影订阅同一项，消费组在此集群唯一且跨重启保持不变。由发布系统在独占集群创建业务 topic 和既有 DLQ，分区数、复制因子和保留期按环境验证。使用私有 Centrifugo 和站内信通道，不跨环境复用项目或凭据。
4. 升级前确认独占连接目标、备份与恢复演练、MySQL 8.4 和 DDL 锁预算。模拟业务和投影使用同一主库的独立连接池（上限为 12 与主池最大连接数的较小者），驱动对每个会话设置 `+00:00` 并在装配时校验。无需修改其他模块或 MySQL 全局时区。直接使用独占测试库的集成夹具仍要求该测试实例默认时区为 UTC。已有错误时区写入的记录先复核单笔事实，避免批量重写时间。
5. 正常走仓库迁移工具，模拟路由要求 `migration_version>=131` 且 `dirty=false`；新库须依次应用全量仓库迁移，已有库只升待应用版本。在 MLC_GO 根目录执行，`HG_STAGE` 为相应阶段，`HG_SIM_CONFIG` 为此环境的绝对配置根。

```bash
# 使用发布系统选定的独立配置，只读核对当前迁移事实；新库若无迁移记录需单独确认。
go run -tags production ./cmd/hg_config_check --env="$HG_STAGE" --config-dir="$HG_SIM_CONFIG" --check=migration-version

# 只在批准的独占库维护窗口执行待应用迁移，禁止在启动脚本中隐式运行。
go run -tags production ./cmd/hg_config_check --env="$HG_STAGE" --config-dir="$HG_SIM_CONFIG" --migrations-dir=./migrations

# 同一目标重查 clean 状态，记录部署所用迁移版本；遇到 dirty 先保留现场。
go run -tags production ./cmd/hg_config_check --env="$HG_STAGE" --config-dir="$HG_SIM_CONFIG" --check=migration-version
```

6. 运维账号按前述本机调试步骤使用 [debug 登记及菜单授权 SQL](../../deployments/trade/hg_debug_access.sql)，仅在隔离的 debug 数据库执行。应用运行账号只需读取登记，不给它登记管理权限。

7. 部署生产标签构建，业务入口按独占配置启动。先检查服务就绪，使用测试 JWT 按 [API 契约](API.md) 查 `GET /capabilities` 应返回 `simulation=true`、`acceptNew=false`。核对旧正式收款未装配、模拟投影进组以及 `mlc_sim_reconcile_pages_total` 随轮扫增长。普通实例上同一路径为 404。

```bash
# 在 MLC_GO 根构建，二进制路径由发布环境提前选定。
go build -tags production -o "$HG_SIM_BINARY" .

# 由已注入独占密钥、网络和进程管理配置的发布环境启动，配置阶段必须与库登记一致。
env SERVER_ENV="$HG_STAGE" MLC_CONFIG_DIR="$HG_SIM_CONFIG" "$HG_SIM_BINARY"
```

## 2. 自动种子与验收

验收入口写入**一次性、未常驻登记的本机 debug 库**。Go 夹具在用例内创建随机化账号、隔离店铺、SKU、收货地址和 IAM 绑定；通过真实开卡、报价、预占、付款、预约、签收、退款和结算生成账本与单据。测试只清理本次授权和登记；资金记录保留给对账。用例不可对已登记的常驻部署运行。

- 先在隔离 MySQL 与 Redis 上准备项目迁移。两者用非默认回环端口；`MLC_COMMERCE_TEST_CONFIG_DIR` 使用按本节准备的**完整** debug 配置根，包含 `video_comment` 本地存储和有效 Kafka 配置。Kafka、Centrifugo 使用独占非默认回环端口。
- 在 MLC_React 根执行 `node_modules/.bin/vite build --mode debug --outDir "$HG_SIM_WEB_DIR"`，给 `VITE_API_BASE`、`VITE_API_URL` 空值，注入一次性 `VITE_SIGN_SECRET`，输出到仓库外的测试目录。将 `MLC_SIM_TRADE_BROWSER_BUILD` 指向构建、`MLC_SIM_TRADE_BROWSER_TEST` 指向 React 仓的 `tests/responsive/hg_browser_interactions.mjs`；Go 接收相同签名材料、`HG_TMP_DIR` 及网关需要的两项隔离凭据。Chrome 和现有 Node 工具链必须可用。
- 在 MLC_GO 根由当前 shell 或秘密管理注入 `SERVER_ENV=debug`、`MLC_COMMERCE_INTEGRATION=1`，以及 `MLC_COMMERCE_TEST_REDIS_ADDR`、`MLC_COMMERCE_TEST_KAFKA_ADDR`、`MLC_COMMERCE_TEST_CENTRIFUGO_ADDR`。确保本机日常 `MLC_DEBUG_MYSQL_PASSWORD` 不覆盖隔离配置，或显式使用隔离值。两个模式按顺序使用同一库。

```bash
# 创建验收夹具并执行 Go、Kafka/Centrifugo、真实 Chrome 及停新恢复。
bash scripts/hg-trade-simulation-acceptance.sh acceptance

# 单独生成阶梯、混合和热点负载；正常输出分位、错误类型、锁和池等待。
bash scripts/hg-trade-simulation-acceptance.sh capacity
```

手工验收用隔离站点的现有运营流程：在 IAM 授权已审核的店主，发布实物 SKU 并调整测试库存，买家登记测试地址和 MFA 后开卡设 PIN。买家下单，商家打包、预约取件；用受权的模拟承运商登记可信轨迹，买家确认收货后在店铺查看权威结算。另建一笔已付未揽收订单，由本人申请售后、店主审核，再核对原卡退款和库存回补。需要测试银行操作时，配置独立的发起和审批权限及两位活动全局超管，双方各自完成 MFA。

## 3. 灰度、停新与前向修复

1. **先停新验收。** 用与隔离部署匹配的测试身份检查能力、旧单查询、售后和对账；核对 Kafka、最老 Outbox、工作队列、数据库池和告警。开关开启后先允许指定测试账号访问，再根据实际延迟、拒绝率、投诉、积压和守恒核对扩人群。容量基线见 [VERIFICATION.md](VERIFICATION.md)。
2. **出现资金、库存或状态差异时停止新增承诺。** 在入口临时停止引入新报价、开户和支付写流量，已受理的请求先排空。为同一部署的全部业务副本设置 `MLC_TRADE_SIMULATION_ACCEPT_NEW=false` 并替换进程，核对所有副本均可读且返回 `acceptNew=false` 后恢复存量流量。此开关是启动配置，不能依赖发布中部分旧副本即时生效。新开卡、报价、消费未使用的报价和未付单的付款授权/确认应返回 `PAYMENT_CHANNEL_UNAVAILABLE`；查询、原命令查证、关单、已有履约及退款、结算和对账仍继续。
3. **保全存量。** 保留部署声明、同库登记、原有密钥、域名、消费组、Outbox/Inbox 和工作者；别用关闭模拟部署或移除路由代替停新。未知付款使用原 `paymentId`/`attemptId` 读权威结果。工单用 `GET /ops/reconcile/cases` 核对；进程恢复后检查 `ORDER`、`ACCOUNT`、`LEDGER`、`EVENT` 游标继续推进。按 [对账与恢复](RECONCILIATION.md) 重放原事件或核准前向修复。
4. **退版本有前提。** 已有模拟订单或账本时，保留迁移 `000120`–`000131`，只运行已验证能处理当前版本和所有存量状态的二进制；不执行回退脚本、重置 schema 版本、删除部署登记、清空账本或覆盖 Redis 表象。发现迁移异常先检查版本、dirty、DDL 实际完成位置和备份。采用审批后的前向迁移/业务补偿；尚无业务写入的空库才可按独占备份恢复并重验。发布系统保留上一兼容构建及配置；不兼容时维持停新前向修复。
5. **恢复新增。** 核对原单结果、原卡退款、库存及对账无新增异常；恢复少量测试流量，再将所有独占副本的开关统一恢复为 `true`。保留此次切换的迁移版本、构建提交、异常工单及 Kafka 实际位点。
