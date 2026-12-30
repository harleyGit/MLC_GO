# 商城支付实施记录

依据：`27_5支付系统设计.md`、`MLC-Multi-Channel-Payment-TechSpec.md` V1.0（2026-12-30）及随后确认的 debug 范围。复用现有 debug 库、卡和订单；新旧卡共用一个入口，外部渠道先放占位配置。pre、prod、外部资金操作不在本次验证范围。

## P00 仓库映射与基线 — PASS

Go `develop` 起点 `acdd444`；Web `master` 起点 `ed80ff3`。Go 工作区已有物流、履约及其测试五处修改和未跟踪的设计原文，保留原状。Web 起点干净。未修改历史迁移。

| 业务 | 权威实现与复用点 | 约束 |
| --- | --- | --- |
| 选款、报价和下单 | `internal/modules/commerce/hg_simulation_order.go`、`hg_commerce_simulation_order_queries.go`，`commerce_order`、`commerce_sim_order`、`payment_order` | 按 SKU 和发布版本重算，订单分别唯一关联 quote_id、payment_id。订单锁先于库存和账户锁。保留历史 `checkout_mode=2` 与渠道存储值以兼容查单、取消、售后。 |
| 银行卡 | `hg_simulation_bank.go`、`hg_simulation_pin.go`，迁移 123–124 | `user_id` 唯一卡；旧卡沿用原账户，开户策略初始 5000000 分。原账户类型和归属唯一，分录以账户和版本去重，业务流水以业务类型和 ID 去重。既有余额没有银行入金凭据。 |
| 收银台 | `hg_route_trade_simulation.go` → `hg_simulation_handler.go` → `hg_simulation_payment.go` | JWT 本人查询，`payment_order` 权威金额、币种、状态和期限；挑战绑定会话及订单/凭证版本。尝试按 `(payment_id,attempt_id)` 唯一，挑战只能使用一次。1501001–1501003 对应不存在、过期、渠道不可用；1503001 幂等冲突，1503004–1503009 授权及余额相关错误。 |
| 资金、库存、通知 | `hg_simulation_repository.go`、`hg_simulation_projection.go`、`internal/events/order/hg_simulation_changed.go` | 同库短事务提交扣款、单订单担保、库存、履约、状态日志和 Outbox；业务首个 Kafka topic 承载 `mall.sim_trade.changed`，Inbox 主键 `(consumer,event_id)`，通知只触发补读。 |
| 退款、结算、审批 | `hg_simulation_after_sale.go`、`hg_simulation_settlement.go`、`hg_simulation_reconcile.go`，迁移 128–131 | 沿用退货数量、退款流水唯一键、每单结算及已有 IAM 审批限制，不给前端设置已付或调整余额的权限。 |
| 其他收款入口 | `hg_checkout.go`、`hg_checkout_payment.go`、`module/hg_module.go` | 既有 `/checkout` 的网关按订单冻结一家商户和渠道；没有可供当前 debug 收银台使用的签约适配器。`/orders/payment` 为另一套 API 测试入口，不用作支付回调。 |
| Web | `src/modules/pages/mall/hg_simulation/` 的入口、VM、订单、卡、收银台、`hg_sim_sync.js` | 原 VM 负责签名、登录主体、超时和取消，Centrifugo 通知触发 GET，前台 2–15 秒退避。复用精准分格式化、版本检查及原链接。 |

### 实测基线

- `go run ./cmd/hg_config_check --env=debug --check=migration-version`：本机 `131 dirty=false`；仓库另有未应用的 `132` 商品图片迁移。`--check=redis` 退出 0。未对 Kafka、Centrifugo 做写入探测。
- `go test -tags production ./internal/modules/commerce/... ./internal/response/... -count=1`：4 包通过；`production` 只选择 Go 构建入口。
- Web `node --test src/modules/pages/mall/hg_simulation/hg_sim_trade_model.test.js`：3/3 通过。可用 ESLint、Vite debug 构建。
- 现有 `hgSimTestDB` 和付款集成测试拒绝默认 3306、6379，还会申请部署登记、写夹具和清理数据。按要求沿用当前 debug 环境，保留这些保护，单独记录未覆盖的验收项。

## P01 收银台能力与订单摘要 — debug 范围 PASS

- `config/debug/app.yaml` 定义五项顺序、启停和空的机构配置引用。`internal/modules/commerce/payment/hg_channels.go` 校验集合；机构适配器未装配前，强开任一外部渠道会拒绝装配。旧部署缺失整个配置节时沿用单卡能力。
- `hg_simulation_repository.go` 在启动期装配；`hg_simulation_payment.go`、`hg_simulation_pin.go` 共用开关。`hg_commerce_simulation_pin_queries.go` 复用支付单唯一键、订单和本人校验，补齐商品、数量、退款和售后摘要。无新增迁移，未重写历史卡或订单。
- 原 `/simulation/payments/cashier` GET 新增 `channels[{code,name,enabled,disabledReason?,action}]`。该接口和 `/simulation/payments/detail` 新增 `title,quantity,channel?,refundedMinor,afterSaleStatus?`。金额、版本均为十进制字符串；已付才显示实际渠道。
- `SERVER_ENV=debug MLC_CONFIG_DIR="$PWD/config" MLC_PAYMENT_DEBUG_CHECK=1 go test -tags production ./internal/modules/commerce -run 'TestHGPayment' -count=1`：在本机核实部署、渠道排序与无归属查询，金额和版本精度通过。`go test -tags production ./internal/modules/commerce/... ./internal/modules/trade ./internal/pkg/hg_router ./internal/pkg/config ./internal/response/... -count=1`：8 包通过。
- 完整规格中的机构交易、回调、退款表及空库升级没有在本次占位配置范围内实施或验收。不能仅改配置放开外部收款。

## P02–P03 本地授权、确认和重试 — 授权验证 PASS，完整资金验收 NOT_RUN

- `hg_simulation_handler.go`、`hg_simulation_pin.go`、`hg_simulation_payment.go`：沿用 `POST /simulation/payments/challenges`（`paymentId,cardId,channel,attemptId`）和 `/confirm`（追加 `challengeId,pin`）。传 `Idempotency-Key` 必须等于尝试号。新端只允许 `MLC_BANK_CARD` 走密码验证，旧端的无渠道协议保留；新挑战去掉渠道或更换尝试号都无效。
- 原 `commerce_sim_command` 用 `payment.authorize` 绑定买家、尝试号、支付单、方式及卡。签发在订单锁下完成，重试返回同一未失效挑战，不延长有效期。`hg_commerce_simulation_pin_queries.go` 按支付单及过期时间失效上次未使用授权。授权不扣钱，确认复用原有单事务、唯一流水、库存及 Outbox；未知结果用原 `GET /simulation/payments/attempts` 和 `/detail` 补读。
- `SERVER_ENV=debug MLC_CONFIG_DIR="$PWD/config" MLC_PAYMENT_DEBUG_CHECK=1 go test -tags production ./internal/modules/commerce -run 'TestHG(Payment|SimChallengeBinding|SimPINVerification)' -v -count=1`：6 个顶层测试通过。`hg_payment_debug_test.go` 使用合成标识在当前 debug MySQL 同一回滚事务实测重放、异参冲突、再次授权后原挑战失效。外部渠道及未知渠道均不能发起或确认卡扣款。没有操作用户账户。
- 机构渠道为占位，不生成测试收款码、跳转、回调或资金流水。跨渠道关单、重启补偿、重复回调及 100 并发实扣未验证。

## P04 Web 统一收银台 — debug 浏览器夹具 PASS

Web `43fba26`：支付、银行卡、买家订单、商家履约及共享交易分别位于 `src/modules/pages/mall/{hg_payment,hg_bank,hg_order,hg_merchant_trade,hg_trade}/`。商品详情及购物车复用已选 SKU、数量和服务端报价；兼容原链接与签名组。单选只切换预览。发起 MLC 银行卡支付时先取授权再打开密码框；未知结果保留尝试号并补读。页面展示支付结果和独立退款金额。

- Web 根目录用 `node_modules/.bin/vite build --mode debug --outDir <工程外空目录>` 构建，`node tests/responsive/hg_browser_interactions.mjs <构建目录> --cashier` 通过。Chrome 夹具覆盖购物车→报价→下单，1440、1024、1023、768、767、390、320 px 无页面横向溢出，四个占位选项无付款写请求、无密码输入，Escape 关闭清空，付款提交响应中断后补读结果，仅提交一次。首轮点击被移动端导航遮挡，测试滚动到可视区中心后重测通过。
- `node --test src/modules/pages/mall/hg_trade/hg_sim_trade_model.test.js src/modules/pages/mall/hg_mall_order_pages.test.js` 16/16 通过；改动范围 ESLint 通过。使用本机 Node 24.7.0，未安装项目约定的 20.19.0。实际登录的浏览器直连 Go 及 iOS Safari 真机 NOT_RUN。

## P05 机构渠道 — 占位保护 PASS，机构接入 BLOCKED

支付宝、微信、银联、其他银行卡均未提供签约商户路由、证书引用和获批的机构环境。当前配置不发起第三方请求，不开放机构回调、退款、结算或生产入口。签名、验签、异步查单、异常退款、渠道账单和轮换联调均未验收。旧卡账户沿用 debug 账本，未发生真实资金转换。

## P06 付款与分次原路退款 — debug 回滚事务 PASS

`hg_simulation_payment.go` 抽出既有短事务内的应用逻辑，由原事务入口管理提交与死锁重试。`hg_payment_debug_test.go` 复用真实报价、预占、授权消费、入账、履约、售后及库存回补代码。测试使用独立随机业务 ID 和当前 debug 库，手工构造已完成密码校验的证明及已审批售后，不代表登录、风控与审批全链路验收。

`SERVER_ENV=debug MLC_CONFIG_DIR="$PWD/config" MLC_PAYMENT_DEBUG_CHECK=1 go test -race -tags production ./internal/modules/commerce -run '^TestHGPayment' -count=1` 通过。两件各 299950 分，100 次**串行**重放：买家 5000000 → 4400100 分，订单担保 599900 分，支付分录 2 条净额 0，建单和付款 Outbox 合计 2 条，库存从 10 件变为可用 8、预占 0、已售 2，履约待打包。分两次原路各退 299950 分后，余额与库存恢复，超量退款、卖家读取买家付款单被拒绝。事务回滚后再次查询该支付单返回不存在。

## P07 运营与可见性 — 现有权限下只读查询 PASS

Go `ad2d1b0`、Web `705df56`。商城管理 → 支付对账复用 `GET /api/v1/commerce/simulation/ops/reconcile/cases`，要求原 `mall:sim_trade:read`。显示渠道及订单、账户、分录、事件异常，原签名游标每页最多 50 条。沿用 `mlc_sim_reconcile_open_cases`，无改账、改已付或凭证管理接口。停用本地卡后不新增报价或订单预占；已提交的建单重试先查原结果。Web IAM 菜单测试 3 项和 Chrome 对账首页、空续页、返回首页通过。机构账单导入、渠道管理审批和告警联动演练 NOT_RUN。

## P08 回归及性能 — 局部 PASS，T26 NOT_RUN

- `go test -race -tags production ./internal/modules/commerce/... ./internal/modules/trade -count=1`：4 包通过，未显式启用的集成用例跳过。另跑上述 debug 付款事务测试。`go vet -tags production ./internal/modules/commerce/... ./internal/modules/trade`、`go build -tags production -o <工程外路径> .`、Go 8 包定向回归、Web debug 构建与改动范围 ESLint 通过。
- 本机 debug 主库：`SERVER_ENV=debug MLC_CONFIG_DIR="$PWD/config" MLC_PAYMENT_DEBUG_CHECK=1 MLC_PAYMENT_DEBUG_READ_BASELINE=1 go test -tags production ./internal/modules/commerce -run '^TestHGPaymentDebugReadBaseline$' -count=1 -v`。4 并发，每执行者间隔 2 ms，10000 个合成支付单 ID 均按预期返回无归属，耗时 5.073 s，1971.3 次/秒，P95 1.533 ms、P99 2.805 ms，非预期错误、行锁等待及连接池等待均 0。共享实例全局提交增量 13，不能归因到本次只读查询。数据仅描述该限速未命中路径，未包含鉴权、查卡、成功付款或退款。
- 现有容量工具需要独占部署登记和端口，会留下大量订单及账户；未在当前有存量数据的 debug 库执行。10000 笔真实订单数据集、并发实扣、Kafka/Redis 停服恢复、进程崩溃、网络故障注入和生产容量均未验证。

## P09 启动、故障处置和回退 — 仅 debug，生产 BLOCKED

1. 确认现有 debug 部署登记、UTC 连接池、MySQL 版本 ≥131 且 `dirty=false`、Redis 与业务依赖可用。配置沿用本机交易环境，渠道开关只在启动时读取。使用已有 IDE debug 入口重新加载 Go；如用命令行，从 Go 根目录以 `SERVER_ENV=debug go run -tags production .` 启动，需先确认端口和后台任务。未自动重启已有进程，未执行 `ensure_debug_deps.sh` 或数据库迁移。
2. 先上线兼容旧端的 Go，再更新 Web。Web 使用原 debug 入口，进入商品详情或购物车，确认订单后检查收银台的 `channels`。无此字段说明服务版本不匹配，应检查服务进程，不能自行开放付款。首次授权后核对金额和卡尾号，只有权威 `PAID` 可以显示成功。
3. 未确认时用原尝试号查证，优先查看支付单、订单、分录和对账异常。对照库存预占、售后和 Outbox/Inbox；保留原事件及业务 ID。不得手工改已付或清除流水，未解决的异常转交有权限的运营。
4. 暂停新交易使用原 `MLC_TRADE_SIMULATION_ACCEPT_NEW=false` 并重新装配服务，保留历史查询和退款处理。版本回退先退 Web，待在途授权失效且已提交尝试核对完毕，再退 Go；没有新增 DDL，无需删表或还原数据。回退流程未实演。
5. 真实渠道仍需完成合规产品选择、商户映射、官方适配器、证书轮换、签名及异常补偿验收、渠道账单核验、容量及发布审批。当前开发范围不具备上线收款条件。
