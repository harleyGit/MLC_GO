# 会员任务 P00–P11 执行记录

本记录采用 2026-12-31 版 `MLC-Membership-TechSpec.md` 和 `MLC-Membership-Implementation-Tasks.md` 的任务编号。上一轮 `Phase 01–05` 及其测试只作为基线证据，参见 [历史记录](implementation-progress.md)。以前的 Phase 05 付费会员对应本轮 P04。本轮 P05 是权益定价。

## 门禁和依赖

| 阶段 | 直接依赖 | 状态 | 验收要点 |
| --- | --- | --- | --- |
| P00 | 无 | DONE | G00 PASS，仓库、基线、差异与隔离环境已核验 |
| P01 | G00 | DONE | G01 PASS，迁移、索引、配置、契约与隔离回填已验收 |
| P02 | G01 | TODO | 成长事务、授权及撤销、版本与游标 |
| P03 | G02 | TODO | 权威源事件、日切、重复与错序 |
| P04 | G01 | TODO | 固定授权段、单未决预约、升级与退款 |
| P05 | G03、G04 | TODO | 权益计价、发放、预占与核销 |
| P06 | G05 | TODO | scoped IAM、MFA、审批与审计 |
| P07 | G06 | TODO | 双仓联调、公共组件与响应式 |
| P08 | G07 | TODO | 缓存和分析投影、私有实时与补齐 |
| P09 | G08 | TODO | 分片、容量、对账与安全归档 |
| P10 | G09 | TODO | 逐项验收、压测、故障及恢复 |
| P11 | G10 | TODO | 授权环境灰度、回滚与交付 |

## P00 工程调查和基线

| ID | 状态 | 证据与约束 |
| --- | --- | --- |
| MLC-0001 | DONE | Go `develop` 为 `81f00d4`，Web `master` 为 `304cb0b`，两工作区干净。Go module `MLC_GO`，manifest `1.24.1`，本机及镜像 `1.26.4`。Go 根入口使用 `production` tag 并隔离 `TestNotes`。Web 有 `package-lock.json`，实际 Node `24.7.0`、npm `11.5.1`，`.nvmrc` 为 `20.19.0`。 |
| MLC-0002 | DONE | `internal/modules/user/service/hg_auth_user_service.go`、`internal/modules/user/middleware` 提供注册、登录和 JWT 会话，`internal/pkg/hg_router` 接入 `RouteSpec`、API Guard 和网关限流。`internal/response` 沿用 HG 旧响应和 v2 `Accept` 协商，`hg_codes_membership.go` 预留模块 24。`migrations/000046`–`000047` 和 `internal/modules/iam` 持有角色绑定、Scope、申请、审批、MFA 和审计。现有 IAM 审批业务类型为授权和角色权限，会员审批不能直接复用授权写入。 |
| MLC-0003 | DONE | `commerce_product_version` 和 `commerce_sku` 保存公开版本，`trade_order`/`trade_order_item`、`payment_order`、`refund_order` 保存订单项和人民币分。`internal/modules/commerce/hg_simulation_{order,payment,settlement,refund}.go` 是虚拟卡建单、扣款、实物完成和退款权威事务。`000096` 店铺会员独立。旧正式 `/checkout` 只有 `HGFormalGateway` 契约，四个机构渠道目前无法实收。券为 `000062` 的独立 CNY 沙箱实现，平台券不存在统一在用接入。`coin`/`wallet` 是 M 币账户和抵扣 owner。 |
| MLC-0004 | DONE | `UserRepo.Insert` 已有会员注册事务 hook。登录成功在 `hgNewSessionTokens` 后确认。`video.interaction.changed` 经 MySQL 关系变更后发送 `membership.growth.qualified`。`mall.sim_trade.changed` 对应隔离订单和退款。现有 `internal/events`、`internal/outbox`、`internal/infrastructure/kafka` 负责 v1 信封、持久 Outbox 和位点。Redis 集中键及 Lua，ClickHouse 有统计/历史适配，`internal/modules/notification` 保留私有收件箱，并通过 `im:iam:<uid>` 推送刷新提示。实名、有效观看、独立审核发布、资料完整性、评价和活动等来源须逐条复核并接入。 |
| MLC-0005 | DONE | Web `hg_router.jsx`、`hg_auth_guard.jsx`、`hg_login_return.js` 提供路由、登录和站内回跳，`hg_net_manager_vm.jsx` → `HttpManagerV1.js` 负责签名和请求。`hg_user_center_vm.jsx`、运营壳、`hg_iam_provider.jsx`、`hg_cashier_page.jsx`、Modal、Toast、Skeleton、共享主题及 `hg_breakpoints.js` 可复用。已有店铺会员页。平台 `/member`、会员状态 Store、后台页面和实时会员事件尚未实现。浏览器验证用 `tests/responsive/`。 |
| MLC-0006 | DONE | 命令与退出状态见下方。 |
| MLC-0007 | DONE | 见下方决策和兼容映射。 |
| MLC-0008 | DONE | 运行隔离和门禁见下方。独占 MySQL 8.4.0 已以 Unix socket、禁用 TCP、UTC 启动并通过 golang-migrate 执行到 `136 dirty=false`。 |

### 当前基线记录

| 检查 | 结果 |
| --- | --- |
| `go test -tags production . ./internal/modules/membership/... ./internal/consumer/membership ./internal/modules/commerce/... ./internal/modules/user/... ./internal/modules/iam/... ./internal/pkg/hg_router ./internal/pkg/config ./internal/outbox ./internal/response/... ./migrations -count=1` | 退出 1。非根包通过，根包复现 `TestHGIMPrivateUploadCannotSignSealedOrUnboundedObjects`、`TestHGIMCallTokenRechecksAuthorityAfterRoomCreation` 两个历史失败。 |
| `go vet -tags production . ./internal/modules/membership/... ./internal/consumer/membership ./internal/modules/commerce/... ./internal/pkg/hg_router ./migrations` | 退出 0。 |
| `go build -tags production -o <临时目录>/mlc-go-baseline .`、错误码目录基线检查、`git diff --check` | 退出 0。 |
| `node --test` 实时、菜单、交易模型、订单、钱包共五文件 | 退出 0，49 项通过。 |
| `npm run lint` | 退出 1，Web 基线 192 个错误，含样例和既有业务文件，未因本轮引入。 |
| `vite build --mode debug --outDir <临时目录>` | 退出 0，950 模块，有既有兼容及分块警告。 |
| `go run ./cmd/hg_config_check --env=debug --check=migration-version` | 退出 0，日常库 `131 dirty=false`。 |
| `migrate -path migrations -database <独占 Unix socket URL> up 136` | 退出 0，隔离库从空库应用 `000001`–`000136`，`136 dirty=false`。 |
| `MLC_MEMBERSHIP_TEST_SOCKET=<独占 socket> go test -race -tags production ./internal/modules/membership/... ./internal/modules/user/module -run 'TestHG(Membership|OrderGrowth|Streak|UserRegistration)' -count=1 -v` | 退出 0，11 个顶层测试通过，含真实 MySQL 成长、退款、签到及注册事务。 |
| `node tests/responsive/hg_browser_interactions.mjs <debug 构建目录> --cashier` | 退出 0，既有 Chrome 收银台 7 档宽度、五种渠道选项、断线补读、对账翻页夹具通过。 |

G00 PASS。对照两仓源码、基线日志与任务 DAG 完成复核。两个历史 IM 用例和 Web 全仓 lint 基线仍失败，后续会员变更须通过受影响包及页面的验证。进入 P01。

### P00 决策记录

1. **权威数据和兼容迁移。** 会员仍在 `internal/modules/membership`，沿用 `users.user_id` 的 `VARCHAR(255)` 及排序规则，在交易归属要求精确字节比较时保留现有谓词。新增版本只扩展并保留旧唯一键。旧流水先保留全局 ID 客户端契约，新增用户级 `seq` 可以逐用户回填和核对。不存在可信旧载荷摘要时保留未校验状态。金额用 CNY 分、EXP 用整数，API 大数十进制字符串，数据库 UTC 毫秒，日线默认 `Asia/Shanghai`。
2. **成长口径。** 普通任务采用发生日及生效规则，点赞改为同用户、视频、业务日。交易按订单项及合格本金保存 P0 和完成时退款基线 R0，之后用实际已授予 EXP 按新增累计退款比例扣回。未取得权威事实的来源保持未接入。历史兑换资产、IAM 和店铺会员归属独立。
3. **付费口径。** 新订单采用固定 `[start,end)` 授权段和每用户单未决预约。合法同时在途的旧已付订单仍需幂等履约。升级采用 §4.3 单当前 VIP 段、无未来 VIP 和未决退款/购买，按率向上取整并冻结版本，只叠加到原 VIP 截止时刻的覆盖层。整笔退款只撤销对应授权，不能平移后续固定授权。旧合并快照可兼容读，无法从原订单、流水和退款证实的权益区间不可猜测重建。示例 35 分/日仅作为隔离环境默认配置。
4. **交易和接口所有权。** 商城继续权威持有 SKU 报价和原交易，支付和退款事实由原链核验。会员发放和核销与 owner 交易分工，使用事务内记录加幂等重试，外部远程调用在事务外。本人 API 保留 JWT 和现有双信封，幂等头迁移保留遗留字段一致性校验。现有主 Topic + `EventEnvelope` 可兼容追加版本字段，无需迁移主题名称。保留 `user_id` 分区键。
5. **环境与验收。** 日常 debug 服务、数据库、Kafka 和 Redis 保持现有数据。写型验收使用独立 MySQL 数据目录、指定端口和固定模拟开关，合成账号与受控测试主题，测试结束关闭并清理。沿用启动参数 `MLC_MEMBERSHIP_ENABLED`、`MLC_MEMBERSHIP_TIME_ZONE`，`membership_growth.enabled` 和 `MLC_TRADE_SIMULATION_*`。后续按销售、新奖励、权益及管理写入口分开灰度，关闭销售保留履约、退款与对账。Go `production` 只选择编译入口。1000 万在线、百万读 QPS 和 10 万成长事件/s 是独立生产规划指标，当前本机测试只陈述实际测量。

### 外部依赖

| 依赖 | 状态与化解路径 |
| --- | --- |
| 机构真实支付 | BLOCKED。当前只有 MLC 银行卡隔离链。待官方适配、签约商户和授权测试环境后另验收。 |
| 视频观看、实名及审核事实 | BLOCKED 于对应任务。服务端有效播放、真实实名或独立审核事实可用后接入，浏览器提交的时长、证件或审核标记不能替代。已有点赞、注册和隔离订单继续复用。 |
| 平台券 owner | 现有沙箱券与正式商城互斥。P05 需定义 owner 幂等端口和真实隔离发放，生产保持关闭，不能从沙箱表宣布可发平台券。 |
| 生产容量、预发布和生产发布 | NOT_VERIFIED。当前单机隔离验收，有多节点资源和发布授权后按 P09–P11 测量与审批。 |

## P01 数据与配置基础

已重新核对 Tech Spec §1–15 与任务书 §0–17。两仓基线复核为 Go `7dfd186`、React `304cb0b`。工程记忆规则独立提交 `3b047af`。P01 依赖 G00。两套独占实例中的迁移、配置、回填和现有交易回归均已验收。

| ID | 依赖 | 状态 | 改动与验证 |
| --- | --- | --- | --- |
| MLC-0101 | G00 | DONE | `model/hg_values.go`、`repository/hg_transaction.go`。UTC 毫秒取整、上海跨年日界、EXP 上限与最小有符号扣减已验证。 |
| MLC-0102 | 0101 | DONE | `000137` 与 `000142` 增量，旧授权键保留。历史 seq 和业务日期先为空，P02 按用户补齐后切换读取。 |
| MLC-0103 | 0101 | DONE | `000138` 订阅、预约、覆盖层、退款事实及履约快照。原聚合保留，历史授权段须依据已核实的交易事实恢复。 |
| MLC-0104 | 0101 | DONE | `000139` 权益、配置、审计、异常及归档。收件箱按用户、消费者、事件三列去重，旧行默认 `membership_growth`。 |
| MLC-0105 | 0102–0104 | DONE | 核对配置版本与生效窗口，已查到 6 个套餐、12 条规则与 36 条权益绑定。 |
| MLC-0106 | 0102–0104 | DONE | `repository/hg_shard.go`、`hg_transaction.go`，单库 1024 虚拟分片，FNV-1a 32 位 UTF-8，路由版本 1。 |
| MLC-0107 | 0101、0106 | DONE | 错误码模块 24 和 `000140`，沿用原业务信封，成功状态在数据字段中表达。 |
| MLC-0108 | 0102、0106 | DONE | `cmd/hg_config_check`、`repository/hg_backfill.go`、`hg_membership_backfill_queries.go`。首次冻结用户主键上界，1–100 行一批，进度和初始化同事务。 |

### P01 初次验证

- MySQL 8.4.0，两个独占 Unix socket，UTC，禁用 TCP。空库执行 `migrate up 136` 退出 0。带历史流水的库执行 `migrate up 4` 到 `140 dirty=false`，退出 0。
- `MLC_MEMBERSHIP_SCHEMA_TEST_SOCKET=<空库实例> go test -tags production ./migrations -run TestHGMembership -v -count=1` 退出 0，3 个顶层用例通过。订阅及权益覆盖旧写入、重复 seed、业务唯一键、跨用户引用、down 保护及重升。收件箱新增同事件不同消费者和同消费者重复测试。
- `MLC_MEMBERSHIP_TEST_SOCKET=<升级库实例> go test -tags production -race ./internal/modules/membership/... -run 'TestHGMembership(ShardGolden|ProfileBackfillMySQL|UserTransactionMySQL|ExperienceBounds|TimeAndDigest)$' -count=1 -v` 退出 0，5 个用例通过。回填 EXPLAIN 分批读取为 `PRIMARY`、估计 3 行，插入源查询为 `PRIMARY` 范围、估计 5 行，配置单行常量查找。此处为小样本计划。
- `000138` 的 ALTER 涉及旧表约束及列类型，`000139` 更换收件箱聚簇主键，`000142` 在线建二级索引。部署前需检查元数据锁、复制延迟、磁盘空间和触发器权限。先迁移再部署新版，开启其他消费者前完成旧应用切换。启用新事实后保留扩展，回退应用版本。

### P01 复审与门禁结果

| 环境及命令 | 结果 |
| --- | --- |
| MySQL 8.4.0 空库实例 `migrate up 136`，随后 `migrate up` | 退出 0，`142 dirty=false`。 |
| MySQL 8.4.0 升级库 `migrate down 6`、权威记录核对、`migrate up` | 退出 0，`142 → 136 → 142` 均干净。46 条既有成长流水累计 560 EXP，14 份档案累计 560 EXP，46 条 Inbox 记录保留。 |
| 设独占 SQL socket，`go test -race -tags production ./migrations -run '^TestHGMembership' -v -count=1` | 退出 0，4 个顶层用例，真实 schema 核对 27 个主键、唯一键和索引。 |
| 设独占 SQL socket，`go test -race -tags production ./internal/modules/membership/... -count=1 -v` | 退出 0，28 个顶层用例。覆盖 12 条历史规则、4 个已接来源、配置非法公式/区间/门槛、跨消费入口、回填数据写入后回滚及重试、并行注册、100 次签到和事件重放、原订单退款。 |
| 隔离 Unix socket MySQL 与独占 Redis，`go test -race -tags production ./internal/modules/commerce -run '^TestHGSimMembership(OrderGrowth\|Subscription)MySQL$' -count=1 -v` | 退出 0，2 个旧链路回归通过。旧夹具改为直接使用已核验的 Unix socket，避免 TCP 连接与服务隔离校验矛盾。支付使用隔离模拟资金。 |
| `go test -race -tags production ./cmd/hg_config_check ./cmd/hg_error_catalog ./internal/response/... ./internal/events/membership ./internal/pkg/middleware ./internal/pkg/hg_router ./internal/pkg/config ./internal/consumer/membership -count=1` | 退出 0。覆盖两种响应信封、整数边界、幂等头、合同载荷和错误目录历史兼容。Kafka 实际恢复仍按后续阶段验证。 |
| `go vet -tags production` 定向检查、`go build -tags production .` 输出到隔离目录、`git diff --check` | 退出 0。定向 `golint` 有既有 MixedCaps 包名及 HG 错误标识规范差异，沿用工程约定。 |

复审修复了 Inbox 查询跨消费者、已过期规则回退旧奖励、历史规则误按新发布校验、旧数据回退缺列以及回填中断取证不足。旧规则/等级发布状态记为 `legacy`，仅保存已知生效时间及摘要。套餐版本保留旧获批运行快照，新增 35 分/日策略和权益保持草稿。

物理表映射：成长档案、规则、日计数和流水沿用 `000133` 系列；永久授权、撤销、签到和断点新增于 `000137`。套餐、报价、预约、授权和履约由 `000138` 与原商城订单项关联。`000139` 保存权益发放和使用、IAM 审批引用、审计、工单与归档；原 `outbox_event` 继续负责投递。`000141` 保留发布元数据，`000142` 添加用户序号和队列索引。P02 在用户锁内完成新事实写入，历史游标兼容策略仍需当阶段验收。接入和字段契约见 [P01 合同](p01-contract.md)。

G01 PASS。进入 P02。
