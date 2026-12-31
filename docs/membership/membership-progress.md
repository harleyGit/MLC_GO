# 会员任务 P00–P11 执行记录

本记录采用 2026-12-31 版 `MLC-Membership-TechSpec.md` 和 `MLC-Membership-Implementation-Tasks.md` 的任务编号。上一轮 `Phase 01–05` 及其测试只作为基线证据，参见 [历史记录](implementation-progress.md)。以前的 Phase 05 付费会员对应本轮 P04。本轮 P05 是权益定价。

## 门禁和依赖

| 阶段 | 直接依赖 | 状态 | 验收要点 |
| --- | --- | --- | --- |
| P00 | 无 | DONE | G00 PASS，仓库、基线、差异与隔离环境已核验 |
| P01 | G00 | TODO | 兼容增量、配置、范围和版本、回填 |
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
