# MLC 商城交易履约 · 实施状态

更新日期：2026-12-23。当前 **T00–T16 `DONE`（本机隔离验收范围），T17 日常 debug 菜单与正式支付接口已配置，原 VS Code 进程待重启**。依据、接口、证据和部署步骤分别见 [IMPLEMENTATION-PLAN.md](IMPLEMENTATION-PLAN.md)、[API.md](API.md)、[VERIFICATION.md](VERIFICATION.md) 和 [DEPLOYMENT.md](DEPLOYMENT.md)。

## 续作坐标

- MLC_GO：`/Users/ganghuang/HGFiles/GitHub/GoProject/src/MLC_GO`，`develop`，审计基线 `4016544`。T00 变更为本目录两份文档及 `internal/modules/wallet/{repository,service}/hg_wallet_test.go`，随 T00–T04 一并本地提交。
- MLC_React：`/Users/ganghuang/HGFiles/GitHub/MLC_React`，`master`，审计基线 `5f6f63f`。买家 `e61aa24`、商家与运营 `ec7e1f0`。
- 输入：`/Users/ganghuang/Downloads/MLC-Trade-AI-Implementation-Tasks.md`、`/Users/ganghuang/Downloads/MLC-Trade-Fulfillment-TechSpec.md`、`/Users/ganghuang/Downloads/MLC-Trade-PC-Prototype.html`。先读两仓库 `AGENTS.md` 与本记录，然后核对两仓库 `git status --short --branch`、`git diff` 和 `git diff --cached`。未跟踪的两份文档也需核对。
- T00 无新增 migration、API、权限或上线变更。已有 `000001`–`000119` 仅应用于一次性本机隔离库，已验证 `119 dirty=false`。
- T01 加入 `trade/hg_simulation*.go`、配置声明、版本化交易事件与权限/错误字典。`000120`、`000121` 仅应用本机隔离库，复核 `121 dirty=false`、6 项权限零默认授权与 10 个业务码；此阶段尚未注册业务路由。
- T02 的 `000122_trade_simulation_foundation` 仅应用一次性隔离库，`122 dirty=false`。`TestHGSimTradeRepositoryMySQL` 验证部署/阶段证明、事务回滚后原键可提交、异参冲突、Outbox 同提交、Inbox 回滚与重放；Commerce 旧 debug、正式适配器和真实 Kafka 回归通过。空基线 `EXPLAIN` 识别买家/店铺新索引为候选，优化器仍选已有索引且排序，后续按代表性数据复验；不据此推断高负载。
- T03 的 `000123_trade_simulation_bank` 仅应用隔离库。真实 MySQL `-race` 测试各发起 100/1000 个并发激活：各一张卡、5,000,000 分及两条对冲分录；验证跨用户流水拒绝、纯领域冻结/余额下限。第一次 1000 请求因夹具连接池未限制触发本机 TCP 错误；按现有隔离交易测试口径改为 12 条池连接，保持 1000 并发请求后通过。旧商城、钱包、权限、根入口和真实 IAM/Redis/Commerce 回归通过。
- T04 的 `000124_trade_simulation_payment_authorization` 隔离库为 `124 dirty=false`。`-race` 验证挑战会话/卡/金额/版本/过期门禁、MySQL 失败次数和重置、真实 Redis 限流及断开后拒绝；既有真实商城与 IAM 路由重跑通过。`BenchmarkHGSimPINArgon2` 在本机 M2 Pro 3 次均值约 129.6 ms、64 MiB/次；不等同支付端到端延迟。新增 MFA 入账命令贯通留待 T06/T15；生产标签构建已通过。

## T00 实际验证

环境：macOS arm64，Go `1.26.4`，Node `24.7.0`（清单指定 `20.19.0` 的 `.nvm` 路径不可用）。使用已有依赖和测试，未安装依赖或启动业务服务。Go 命令使用 `GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off GOFLAGS=-mod=readonly`，显式令涉及写服务或连接真实依赖的集成测试开关为 `0`。

| 范围 | 状态 | 证据 |
| --- | --- | --- |
| Go Commerce、旧商城、迁移静态检查、地址、IAM、通知、Router、响应、Outbox | PASS | 定向包通过。Router 含 `TestHGCommerceCatalogGuardAndRootPrefix`、`TestHGCommerceFormalCheckoutOnlyInMatchedPreOrProd` 和 `TestHGCommercePaymentCallbackJWTGuardAndIAM`（`httptest` 与替身，验证根入口装配/签名/权限和环境限制）。`commerce/module`、`consumer/commerce_catalog` 无独立测试文件。 |
| Go 根入口和环境门禁、消息基建、错误码 | PASS | 根包回环绑定、配置三条件、`internal/events` 和 Kafka 定向包通过；`hg_error_catalog` 历史字典兼容检查退出 0。Go 根包只运行了交易环境相关测试。 |
| Go M 币钱包既有回归 | PASS（修正后） | 初次 `wallet/repository` 和 `wallet/service` 失败：夹具按人民币分和 M 币 1:1，违反[现有实现](../../internal/modules/recharge/hg_recharge_rate.go) 的 1 元 = 1 币规则。获准后更新新档位夹具，保留历史快照按原值重放和金额边界断言。`MLC_WALLET_DEBUG_PAYMENT_ENABLED=false go test -tags production -count=1 -timeout=45s ./internal/modules/wallet/... ./internal/modules/recharge/...` 通过；Web 钱包/签名另复跑 54/54。 |
| React 商城、钱包、地址、IAM、请求签名和消息接入回归 | PASS | 两组 Node 测试 119/119、39/39；含 SKU、报价、原请求重试、订单分页、钱包丢响应恢复、地址旧响应、会话续签/多 Tab、权限及账号级实时事件。使用 Node/SWC 的进程内测试，未运行真实浏览器 E2E。 |
| 真实 MySQL、Redis、Kafka 基线 | PASS | MySQL 8.4.0 走 `hg_config_check` 迁移至 `62`，执行 `TestHGCNYSandboxLifecycle` 后迁移至 `119`；权威表为 InnoDB、会话时区 UTC。现有 Commerce 的模拟交易、正式结算（测试适配器）、会员、真实 JWT/API Guard/IAM/Redis/MySQL 路由及 Redis 故障后回源用例通过。共享 Outbox 在 producer 缺失时保留，接入一次性 Kafka 3.7.1 后三条事件成功投递并从新组重放 Inbox。 |
| 新卡闭环、真实 Centrifugo、浏览器 E2E、容量与对账 | NOT_RUN | T00 的集成只验证已有链路及基础设施；Centrifugo 与新模式 A01–A20 按对应任务实施。 |

### 已执行命令

Go 工作目录为 MLC_GO。第一条特意关闭所有用例的真实依赖开关，包含既有钱包失败；其余三条退出 0。

```text
MLC_COMMERCE_INTEGRATION=0 MLC_MALL_CNY_INTEGRATION=0 MLC_MALL_IMAGE_INTEGRATION=0 MLC_MFA_RECOVERY_MYSQL_INTEGRATION=0 MLC_BUSINESS_SCOPE_READONLY=0 MLC_AUTH_SESSION_REDIS_INTEGRATION=0 MLC_IAM_TEMPLATE_PUBLISH_INTEGRATION=0 MLC_NOTIFICATION_KAFKA_INTEGRATION=0 go test -tags production -count=1 -timeout=45s ./migrations ./internal/modules/commerce/... ./internal/modules/product ./internal/modules/mallcny ./internal/modules/wallet/... ./internal/modules/user/... ./internal/modules/iam/... ./internal/modules/notification/... ./internal/pkg/hg_router ./internal/response/... ./internal/outbox ./internal/consumer/commerce_catalog
go test -tags production -count=1 -timeout=30s -run '^TestHGCommerceDebugTrading(OnlyBindsLoopback|RequiresThreeGates)$' . ./internal/pkg/config
MLC_KAFKA_INTEGRATION=0 go test -tags production -count=1 -timeout=45s ./internal/events/... ./internal/infrastructure/kafka ./internal/pkg/kafka
go run ./cmd/hg_error_catalog -baseline docs/error-codes.v1.json > /dev/null
```

React 工作目录为 MLC_React。以下两条退出 0。

```text
node --test src/api/hg_api_url.test.js src/modules/auth/hg_auth_guard.test.js src/modules/iam/hg_access_evaluator.test.js src/modules/iam/hg_business_realtime.test.js src/modules/pages/mall/*.test.js src/modules/pages/mall/hg_commerce_category_template/hg_commerce_template_model.test.js src/modules/pages/mall/hg_merchant_publish/hg_publish_contract.test.js src/modules/pages/user/wallet/*.test.js
node --test src/api/hg_sign_path.test.js src/modules/pages/user/address/hg_address_book_page.test.js src/modules/pages/user/user_center/hg_security_center/hg_security_center_page.test.js src/modules/pages/user/user_center/hg_security_center/hg_security_recovery.test.js src/modules/pages/operation_management/role_permission/hg_role_permission_vm.test.js src/modules/pages/operation_management/notify_channel/hg_notify_channel_vm.test.js
```

## 任务依赖状态

| 任务 | 状态 | 门禁/验证记录 |
| --- | --- | --- |
| T00 工程审计 | DONE | 钱包夹具修正后回归通过；真实 MySQL/Redis/Kafka 基线通过。 |
| T01 契约与状态机 | DONE | 金额、溢出、状态、归属、签收及 `debug/pre/prod` 隔离模式表驱动测试通过。权限迁移与线上字典兼容检查通过，真实 MySQL/Redis 的既有 Commerce 与入口回归通过。 |
| T02 迁移、仓储、幂等、Outbox | DONE | 隔离 schema、MySQL 回滚、命令重放、事务 Outbox/Inbox、历史链路回归已测试。 |
| T03 虚拟银行和复式账本 | DONE | 已实现隔离卡、账户、复式分录、本人流水及通常入口；真实并发发放及回归通过。 |
| T04 PIN 与交易挑战 | DONE | PIN、IAM 强验证、挑战签发及事务内复核已实现；单测和真实 MySQL/Redis 定向验收通过。 |
| T05 订单报价、SKU 库存 | DONE | `TestHGSimQuoteReplayCancelMySQL`、`TestHGSimInventoryConcurrencyMySQL` 在 MySQL 8.4 `-race` 通过：改价和地址变化拒绝、同报价/同请求幂等、旧模式及其他买家隔离、取消只释放一次。1000 请求竞争 100 件库存：100 成功、900 售罄、库存 `0/100/0`（可售/预占/成交）。 |
| T06 支付、关单原子仲裁 | DONE | `000125` 在隔离 MySQL clean。`TestHGSimPaymentAtomicMySQL -race` 通过 100 次原尝试单扣、599900 分扣后余额 4400100、两条分录和零、跨订单余额不足、支付/关单竞态、提交前回滚、原尝试结果查询及过期释放。提交响应丢失的实际网络注入留待 T14/T15。生产标签构建，钱包、旧 CNY 与正式适配器回归通过。 |
| T07 订单与实时投影 | DONE `078ba5d` | `000126` 隔离 MySQL `126 dirty=false`；`TestHGSimBuyerOrderPagesMySQL -race` 验证 52 单分两页、稀疏筛选、他人搜索和游标拒绝；`TestHGSimProjectionKafkaMySQL -race` 使用事务 Outbox 字节、真实 Kafka 及 Centrifugo v6.2.4，断言未处理不提交位点、同组接管从位点 1 推进到 5、乱序不回退、重复不重发、本人私有提示及断线后主库/通知补读。周期 dispatcher 基线见 T00；此处未拉起主 HTTP 服务或验证浏览器连接代理。生产标签构建、Kafka/通知/Router/响应及旧付款回归通过。 |
| T08 商家履约和物流适配 | DONE `cea3a80` | `000127` 隔离 MySQL `127 dirty=false`。`TestHGSim(FulfillmentAndTrackingMySQL\|LogisticsSignature) -race` 使用真实 MySQL/Redis 验证实际付款后本店权限、未付及跨店拒绝、地址审计解封、重复预约、适配器超时、两工作者单次认领、取消换单、运单号唯一、旧单迟到、乱序、轨迹去重与可信签收。验签的原始正文和时间窗口由单测覆盖；整条签名 HTTP 链路留 T15。Go 生产标签构建、迁移静态和旧商城回归通过。店铺沿用现有已审核店主作用域，未扩展代管店员授权。 |
| T09 确认收货与结算 | DONE `0f2ad28` | `000128` 已验证 `128 dirty=false`。`TestHGSimReceiptAndSettlementMySQL -race` 验证未签收、他人、未到期及冻结时拒绝；30 路买家/自动确认只完成一次，30 路并发结算仅一组分录。实付 599900 分，担保余额 0，店铺子账户增加 599900 分，两条分录净额 0。`TestHGSimReceiptPolicy` 及 T06–T08、旧商城与正式适配器回归通过。 |
| T10 退款与售后基础 | DONE `d89eb4c` | `000129` 隔离 MySQL `129 dirty=false`。`TestHGSimRefundAndSettlementMySQL -race`：每次 20 路重放，单 SKU 两件分两次退款，原卡恢复至 5000000 分，库存 `6/0/0`，每笔 599900 分和两条净额为零的分录；已发审核需退货工单，结算与申请竞争使用同一订单锁，已结算留人工单。`TestHGSimReviewReturnGate`、T06/T08/T09、旧商城正式适配器、生产标签构建通过。 |
| T11 银行运营监管 | DONE `2340bef` | `000130` 隔离 MySQL `130 dirty=false`。`TestHGSimBankSeparateApprovalMySQL -race` 使用真实 IAM、MySQL、Redis 和 TOTP，从两名活动超管独立审批，验证自批、错误 MFA、越权、申请过期、版本变化、禁止负余额、重复裁决、冻结风控版本；新增 1000 分仅一笔，开户策略只影响新卡，实际审批事件重复投影仅一条卡主通知。真实开户 100/1000、退款和 Kafka/Centrifugo 投影回归及生产标签构建通过。 |
| T12 React 买家闭环 | DONE，React `e61aa24` | `TestHGSimBuyerBrowserHTTPMySQL -race` 由 Chrome 走真实签名、JWT 会话、MySQL、Redis 和 IAM TOTP：确认页、开卡及设 PIN、错误 PIN、真实建单及付款成功后截断 HTTP 正文、刷新和两标签补读、不提前确认收货、无运单空态和售后申请。只创建一单，付款命令共两次（错误 PIN 一次、正确 PIN 一次），实扣 599900 分，余额 4400100，账本两条净额零，库存 `9/0/1`。独立 UI 夹具覆盖 320/390/768/1024/1440px、Escape 清空 PIN、丢响应恢复及原商城响应式回归。定向 ESLint、预发布构建、134 项 Node 用例、Go 标签构建与回归通过。可信签收后的浏览器收货已由 T13 验证。 |
| T13 React 商家与运营闭环 | DONE，React `ec7e1f0` | `TestHGSimStaffBrowserHTTPMySQL -race` 通过：真实 shop 作用域及买家直达负向、店主拒绝售后和审计解封、批量打包、后台预约、授权承运商四阶段、买家确认收货、结算账本两条净额零及担保归零、两名运营 TOTP 发起/审批、无自批入口、原卡模拟增量 1000 分。Chrome 覆盖 320/390/1024/1440px 店主视图；UI 夹具另验证批量部分成功/冲突与空游标页。93 项定向 Node、ESLint、预发布构建、Go Commerce/Router/响应回归通过。扩大到 `hg_navigation_integration.test.js`、`hg_page_registry.test.js` 的两项失败在 React `e61aa24` 归档独立复现；真实 Chromium 路由回归通过。 |
| T14 可靠性、可观测、对账 | DONE `7a342f0` | `000131` 仅应用隔离 MySQL，`131 dirty=false`。真实集成注入一分担保漂移：异常单拒绝拨款并保留单一工单，健康单照常结算；复原后须游标工作者核验才放款，未重复入账。验证实际工作者指标、Inbox 缺口与恢复、DB 连接池失效后续作、Redis 客户端断开后原付款尝试和实际 Kafka/Centrifugo 同组接管。故障在客户端连接和消费者层注入，未进行基础设施进程重启或亿级全量合账。管理指标及 3 条规则通过 `promtool check rules`；Go 生产标签构建和相关包回归通过。 |
| T15 端到端与容量基线 | DONE，Go `e5908c0` / React `560f481` | 真实浏览器签名回调通过权限、缺签、过期、正文变更、乱序、换单、同 ID 异内容和重放；签收后完成收货与结算。100/1000 同原建单命令均只预占一次；1000 请求争抢 100 件无超卖。维护期权威付款查询和原卡退款仍可用。商家游标修复后由 51 条候选驱动，真实 72 笔分成 50＋22。容量、Kafka lag `4→0`、A01–A20 和未验证边界见 [VERIFICATION.md](VERIFICATION.md)。Commerce `-race`、Chrome 及生产标签构建通过。 |
| T16 交付与灰度 | DONE（本机演练） | 交付独占环境、Kafka 示例、47 个 HTTP 操作的 Swagger、种子及验收入口、迁移与前向修复手册。真实生产 Commerce 装配停新后保留原付款和尝试，拒绝跨用户付款及运单查询，关单及原卡退款后库存 `10/0/0`、原卡 `5000000` 分，两条退款分录净额零；对账工作者继续推进。重启隔离 MySQL/Redis/Kafka/Centrifugo 后全套通过，发现并加入 MySQL 显式 UTC 启动门禁，迁移仍为 `131 dirty=false`。本机离线核对 170 个 SKU、600 个账户及 1150 条分录无数量或余额差异。实际 pre/prod 模拟集群部署、负载下容灾及规模验收未执行。 |
| T17 日常 debug 超管菜单与正式渠道预留 | 已配置，待 VS Code 重新启动主服务 | React `aa820f8`。本机 debug 全局超管的虚拟银行卡管理、模拟承运商、模拟售后核对已通过 IAM 权威核验。模拟交易限定在 debug，采用同库专用 UTC 连接池。微信、支付宝的受信网关契约已在隔离 MySQL 各自验证，未接真实商户。日常账号核对和隔离 Chrome 证据见 [VERIFICATION.md](VERIFICATION.md)。 |

## 下一步与恢复

1. T00 基线使用当前会话新建的 `mlc-trade.bpKsiz` 临时环境：MySQL `127.0.0.1:43376`、Redis `127.0.0.1:46379`、Kafka `127.0.0.1:49092`（`mlc-trade-kafka-bpksiz`）。后续先验证实际监听及迁移版本再复用，仅通过本次隔离配置；连接配置及日志留系统临时目录。
2. T00 真集成命令使用 `SERVER_ENV=debug MLC_COMMERCE_INTEGRATION=1 MLC_COMMERCE_TEST_CONFIG_DIR=<隔离目录>/config`，附 `MLC_COMMERCE_TEST_REDIS_ADDR=127.0.0.1:46379` 跑 `TestHG(CommerceDebugLifecycle|FormalCheckoutMySQL|MemberCartAndPaidEntitlement|CommerceAttributeHTTPMySQL|PublishedTemplateCacheRedisMySQL)`，附 `MLC_COMMERCE_TEST_KAFKA_ADDR=127.0.0.1:49092` 跑 `TestHGGovernanceOutboxInboxMySQL`。旧 CNY 用例在版本 62 时从隔离目录的镜像包路径执行编译好的测试二进制；其硬编码相对配置只解析到临时目录。
3. T07 集成复用第 2 步变量，追加 `MLC_COMMERCE_TEST_CENTRIFUGO_ADDR=127.0.0.1:48480`，由一次性网关配置注入 `CENTRIFUGO_HTTP_API_KEY`、`CENTRIFUGO_CLIENT_TOKEN_HMAC_SECRET_KEY`，执行 `go test -race -tags production -count=1 -v -run '^TestHG(SimProjectionKafkaMySQL|SimBuyerOrderPagesMySQL|SimCursorScopes|SimPaymentAtomicMySQL|CommerceDebugLifecycle|FormalCheckoutMySQL)$' ./internal/modules/commerce`。
4. T08 复用第 2 步隔离变量和 Redis，执行 `go test -race -tags production -count=1 -v -run '^TestHG(SimFulfillmentAndTrackingMySQL|SimLogisticsSignature|SimBuyerOrderPagesMySQL|SimPaymentAtomicMySQL|CommerceDebugLifecycle|FormalCheckoutMySQL)$' ./internal/modules/commerce`。回滚仅适用于尚未写入模拟运单及审计的库；有历史改用前向修复。
5. T09 使用第 3 步 Kafka/Centrifugo 及 Redis 变量，执行 `go test -race -tags production -count=1 -v -run '^TestHG(SimReceiptAndSettlementMySQL|SimReceiptPolicy|SimFulfillmentAndTrackingMySQL|SimProjectionKafkaMySQL|SimPaymentAtomicMySQL|CommerceDebugLifecycle|FormalCheckoutMySQL)$' ./internal/modules/commerce`。生产标签构建与 Commerce、Router、响应、迁移包通过。
6. T10 使用第 2 步隔离环境和 Redis，执行 `go test -race -tags production -count=1 -v -run '^TestHG(SimRefundAndSettlementMySQL|SimReviewReturnGate|SimReceiptAndSettlementMySQL|SimFulfillmentAndTrackingMySQL|SimPaymentAtomicMySQL|CommerceDebugLifecycle|FormalCheckoutMySQL)$' ./internal/modules/commerce`。
7. T11 使用第 3 步变量，执行 `go test -race -tags production -count=1 -v -run '^TestHGSim(BankSeparateApprovalMySQL|BankRequestBounds|BankActivationMySQL|RefundAndSettlementMySQL|ProjectionKafkaMySQL)$' ./internal/modules/commerce`。运营夹具的 IAM 授权、MFA 与密码只存在于隔离环境；策略用第二次有效审批复原。
8. T12/T13 真实浏览器集成在 React 仓以 `VITE_API_BASE='' VITE_API_URL='' VITE_SIGN_SECRET=<本次隔离签名材料> npm run build:pre -- --outDir <隔离目录>/web-staff` 构建；Go 复用第 2 步隔离变量，传相同 `VITE_SIGN_SECRET`、`MLC_SIM_TRADE_BROWSER_BUILD=<隔离目录>/web-staff`、`MLC_SIM_TRADE_BROWSER_TEST=<React仓>/tests/responsive/hg_browser_interactions.mjs`、`HG_TMP_DIR=<批准的临时目录>`，执行 `go test -race -tags production -count=1 -v -run '^TestHGSim(Buyer|Staff)BrowserHTTPMySQL$' ./internal/modules/commerce/module`。同包测试复用生产 Commerce 的 IAM 授权器。夹具套件另运行 `node tests/responsive/hg_browser_interactions.mjs <隔离目录>/web-staff`。真实用例在成功提交后发送响应头并截断正文；测试流水留在隔离库。
9. T14 用第 2 步变量执行 `go test -race -tags production -count=1 -v -run '^TestHGSim(ReconcileHoldsAndResumesMySQL|PaymentAtomicMySQL|BankSeparateApprovalMySQL|RefundAndSettlementMySQL|ReceiptAndSettlementMySQL)$' ./internal/modules/commerce`；用第 3 步变量复跑 `TestHGSimProjectionKafkaMySQL`。两组分开通过。`000131` 的运维和全量扫描边界见 [RECONCILIATION.md](RECONCILIATION.md)。
10. T15 用前述隔离变量，执行买家/商家浏览器、Commerce 正确性测试及 [容量命令](VERIFICATION.md#复跑命令)。钱包、通知、Router、响应、配置及迁移包通过。根包扩检的两个 IM 用例 `TestHGIMPrivateUploadCannotSignSealedOrUnboundedObjects`、`TestHGIMCallTokenRechecksAuthorityAfterRoomCreation` 在 Go `aede1e6` 归档复现同一失败，与本阶段改动无关。
11. T16 从 [部署细则](DEPLOYMENT.md) 准备完整独占配置并确保 MySQL 全局和连接 UTC。在独占 debug 环境顺序运行 `bash scripts/hg-trade-simulation-acceptance.sh acceptance`、`bash scripts/hg-trade-simulation-acceptance.sh capacity`。启动配置、停新及恢复的实际结果见 [交付演练](VERIFICATION.md#交付演练)；推送和实际发布另行授权。
