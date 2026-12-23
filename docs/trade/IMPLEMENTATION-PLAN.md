# MLC 商城交易履约实施计划 · T00 工程审计

审计日期：2026-12-22。当前任务状态、验证命令和续作入口见 [IMPLEMENTATION-STATUS.md](IMPLEMENTATION-STATUS.md)。

## 1. 审计结论与范围

**复用现有人民币商城的商品、SKU、库存、订单及支付/退款事实表。新增隔离的虚拟卡账本、支付授权和履约状态。** 首期为单 SKU、单店、单收货地址、单包裹的实物交易；模拟人民币金额以分记账。规格建议初次开户发放 5,000,000 分，支付时限 15 分钟、发货目标 48 小时、签收后 7 天自动确认；结算窗口独立配置。线上正式渠道、M 币商城和旧模拟流程各自保留原行为。

已完整读取 `~/Downloads/MLC-Trade-AI-Implementation-Tasks.md`（174 行）、`MLC-Trade-Fulfillment-TechSpec.md`（475 行，V1.0）和 `MLC-Trade-PC-Prototype.html`（101 行），并核对两个仓库的 `AGENTS.md`、清单、迁移、代码与测试。HTML 包含商品、确认、收银台、买家订单、商家订单、模拟物流、运营七个视图，交互布局可用作参考。其固定示例资金、客户端关单、即时退款、即时结算和模拟审批均属于内存演示。

| 工程 | 工作目录、版本和入口 |
| --- | --- |
| MLC_GO | `/Users/ganghuang/HGFiles/GitHub/GoProject/src/MLC_GO`，`develop` 基线 `4016544`。Go 模块声明 `1.24.1`，本机 `go1.26.4 darwin/arm64`；`main_production.go` → `mlc_main()` → `main_mlc_project.go`，网关挂载模块并管理后台任务关闭顺序。`production` 是构建标签，环境取决于 `SERVER_ENV` 与实际加载的配置。 |
| MLC_React | `/Users/ganghuang/HGFiles/GitHub/MLC_React`，`master` 基线 `5f6f63f`。`package.json` 声明 React/React DOM `^19.1.0`、React Router `^7.5.3`、Vite `^7.1.2`；`.nvmrc` 为 `20.19.0`。`src/main.jsx` → `src/App.jsx` → `src/modules/router/hg_router.jsx`，页面在 `src/modules/pages/`。 |
| 数据库证据 | 仓库迁移最高版本为 `000119_scan_permissions`；实际运行库版本、表引擎、索引、隔离级别、会话时区及数据量尚未核实。以下 schema 结论来自 DDL、SQL 常量和调用链。 |

## 2. 权威数据与复用映射

| 规格领域 | 已有事实及证据 | 首期实施映射 |
| --- | --- | --- |
| 商品、SPU、SKU、即时价格 | `000063`、`000093`、`000094`、`000116`：`commerce_product`、`commerce_product_version`、`commerce_sku`、`commerce_sku_identity`、`commerce_sku_offer`；`internal/modules/commerce/hg_catalog.go`、`hg_offer.go`、`internal/pkg/mysql/queries/hg_commerce_order_queries.go`。稳定库存键是 `(product_id,sku_code)`；展示 SKU 按已发布版本读取。 | 沿用商品上架、店铺准入、规格和媒体授权；报价读权威价格与可售状态，保存版本、规格、数量、金额及可访问媒体引用。禁用 SKU、跨商品 SKU 与非实物都必须拒绝。 |
| 店铺与收货地址 | `000040` 的 `mall_merchant` 存店铺 ID、所有人和审核状态；`000049` 的 `user_addresses` 有 `UNIQUE(address_id)`、本人索引和默认地址约束。`internal/modules/user/{handler,repository}/hg_address_*.go` 与商城建单 SQL 都使用可信用户 ID；现有地址 API 同时返回内部 `id` 和业务 `addressId`。 | `shopId` 映射 `merchant_id`；下单用 `addressId`，锁定或条件复核 `address_id + user_id` 及版本；勿用毫秒 `updated_at` 猜测并发唯一性。新模式冻结独立加密订单快照，订单地址与通讯录后续修改解耦。未发现店铺专用取件地址权威记录；T08 增加店铺范围的取件点，不挪用买家通讯录。 |
| 订单、行项目与报价 | `000037` 的 `trade_order`、`trade_order_item`，`000064` 的 `commerce_order` 按 `trade_order_id` 一对一补齐单 SKU 快照、买卖双方、金额和截止时间。两类订单表已有买家+请求唯一键及哈希；`hg_order.go:193–205` 的旧 debug 报价只试算商品金额与库存，建单时重新核价及核验地址归属，尚无一次性持久化 `quoteId`。`internal/modules/trade/hg_trade.go` 为模型/接口，实际写入在 Commerce 等调用方。 | 复用三张事实表与建单事务。仅补一次性报价、受保护地址快照、状态版本/日志；`quoteId` 消费与建单一起提交。同一请求原样重放，异参冲突；明确新通道的幂等键命名空间，保留已有唯一键和历史哈希。 |
| 库存与预占 | `000064` 的 `commerce_inventory` 有 `available/reserved/sold/version` 与非负约束，`commerce_inventory_reservation` 每订单唯一；`000066` 有 `commerce_inventory_adjustment`，`000098` 已扩预占 `status=4` 表示退款回补。`hg_order.go:217–335` 同事务预占及建单，条件 `available>=quantity`，`hg_checkout_payment.go` 有正式库存提交、释放与回补路径。 | 以 `reserved` 对应 `HELD`，沿用预占、成交及释放的条件更新与受影响行检查；按审核通过的可返件数回补，保持库存守恒。旧 debug 已售退款不自动回补；新模式在 T10 明确部分回补的累计上限和重放规则。首期保留现有单行权威库存，热点桶需实测后另评估。 |
| 支付、退款 | `000037` 的 `payment_order`、`refund_order` 已有订单关联、金额、状态和幂等记录，旧支付单支持多次尝试。`hg_simulated_payment.go` + `000067` 验签并登记 `SIMULATED` 事件，能推进订单和库存；`hg_checkout*.go` + `000098` 有 `HOSTED` 渠道接口和补偿。`internal/modules/{payment,refund}/` 已有基础数据模型。 | 新模式中为每订单绑定唯一虚拟卡支付 ID，复用 `payment_order` 的金额与权威终态；绑定可通过新模式的一对一约束实现。独立挑战与尝试表保存授权结果和防重放状态；保留全表多尝试兼容性。`refund_order` 复用为退款事实，另绑定售后与真实虚拟账本交易。 |
| M 币钱包、旧交易 | `000036` 的 `account`、`account_ledger` 是 M 币余额和流水；`000038` 后，`internal/modules/wallet/repository/hg_wallet.go` 新充值写 `payment_recharge_order` + `trade_order`，历史 `wallet_recharge_orders` 有独立迁移入口。`internal/modules/product/hg_mall_order_repository.go` 的确认、结算、退款围绕原 M 币流水；`000041`/`000042` 的 `mall_inventory`、`mall_pending_order`、`mall_fulfillment` 属旧 M 币链路。`000062` 的 `mallcny` 使用单独的 `hg_mall_cny_*`。 | 复用结构上的整数、快照、事务和幂等约定。卡、发行科目、买家/商家模拟账户、单订单担保与不可变复式分录有独立存储和权限。新模式无充值、提现、兑换或信用透支；旧收款事件、充值余额和 M 币履约事实不能作为虚拟卡付款凭证。 |
| 履约、物流、售后和结算 | CNY `commerce_order` 只有 `carrier/tracking_number/shipped_at`，`HGShip` 与 `HGShipSimulated` 录单即改为已发货；无可信揽收/签收、预约、轨迹、售后单、结算账本。旧 M 币确认入口只有人工录单产生的物流状态。 | CNY 新模式补一对一履约、运单代际/有效运单声明、预约、可信轨迹、售后与结算记录；订单主状态映射旧粗粒度状态，单独表达履约、支付、售后和结算。换单后的旧事件只保留在旧包裹。确认和自动确认共用一个权威命令；确认收货与资金结算分别查询。 |
| 购物车、会员、优惠 | `000096`、`hg_cart.go`、`hg_membership.go` 已有本人购物车、同店 `applyMembership` 模拟折扣、权益版本；`hgReserve` 建单时会清理匹配的购物车行。旧 `mallcny` 有券与拼团，正式 `commerce_checkout` 有拼单、M 币抵扣。 | 单买不隐式移除购物车商品；从购物车结算才沿用本人匹配项清理。首期按规格推荐展示无优惠时的完整价格；请求所选权益不可用时明确拒绝，禁止忽略后按原价成交。已有通道的权益、券、抵扣和拼团保持原样；如首期启用同店模拟会员折扣，复用 `hgApplyMembershipDiscount` 并冻结适用权益版本。 |

### 单体事务可行性

`main_mlc_project.go:411–444` 将同一个 `HGSQLManager` 交给钱包、旧商城及 Commerce；`commerce/module/hg_module.go:54–98` 从 `GetSQLDB()` 装配订单仓储。现有 InnoDB DDL 和 `HGOrderStore.hgReserve` 证明工程已有 `BeginTx`、条件库存更新、订单/明细/预占同事务和失败回滚的接入点。正式结算已借该事务写支付扩展；`outbox.Repository.SaveTx` 已支持同一 `*sql.Tx` 入箱。单体模式可以沿用这条路径；当前尚无新卡支付事务的真实 MySQL 执行证据。

建议对新模式的既有订单统一按 `commerce_order` → 支付/挑战与凭证版本 → 库存预占与库存 → 账户业务 ID 固定顺序锁定；业务动作不交叉使用另一套锁序。创建只写未公开的新单；确认、自动关单、退款及结算竞争同一订单状态。T01 列锁序与状态表，T02/T05/T06 验证与商品报价、库存盘点以及后台任务交叉时的锁图。事务内使用数据库时间与 CAS；外部 I/O、耗时 PIN KDF、Kafka 分别在锁外执行。提交未知按原业务 ID 从主库查询；仅对可确认已回滚的瞬时错误做有界重试。

## 3. API、IAM、安全及事件接入

### 现有 API 清单

以下为实际前缀与主要入口。同一请求语义优先复用已有处理逻辑；新模式地址、表示与权限契约由 T01 确定。

| 路由 | 权限、含义及兼容性 |
| --- | --- |
| `/api/v1/commerce/products`、`/products/detail`、`/products/sku-options`、`/cart/items` | `internal/pkg/hg_router/hg_route_commerce.go`；现有目录与本人购物车。`/merchant/products/offers` 复用本店 SKU 报价和库存盘点。 |
| `/api/v1/commerce/orders/preview`、`/orders`、`/orders/detail`、`/orders/{cancel,payment,refund}` | 旧 Commerce debug 路径（进程和加载配置均为 `debug`，且 `MLC_COMMERCE_DEBUG_TRADING=true`）；支付创建待回调事实，`/admin/simulated-payment/{callback,settle,reconcile}` 属原 debug 管理路径。新模式需独立入口和命令隔离。 |
| `/api/v1/commerce/checkout/{capabilities,preview,orders,groups}` 与 `/checkout/orders/{detail,payment,refresh,cancel,refund}` | 正式路径只在匹配的 `pre`/`prod` 注册；`HGFormalGateway` 由部署注入，本仓库默认装配无渠道，能力不可用。不得为正式入口装模拟回退。 |
| `/api/v1/commerce/merchant/orders`、`/merchant/orders/detail`、`/merchant/orders/ship` | `mall:order:read` 或 `mall:order:ship` 加店铺资格，目前 SQL 按该用户拥有的已核准店铺查询；按环境过滤 `checkout_mode`，录单即发货。新模式复用商城商家工作台，服务端增加状态和作用域检查。 |
| `/api/v1/mall`、`/api/v1/mall/cny`、`/api/v1/wallet` | 依次为 M 币商城、独立旧 CNY 沙箱、M 币钱包。现行旧 M 币确认收货、结算和退款由原通道处理。 |
| `/api/v1/profile/addresses`、`/addresses/detail`、`/addresses/default`，`/api/v1/notifications` 和 `/api/v1/notification/preferences` | 本人地址列表/维护、默认地址；本人站内通知列表/计数/偏好。复用现有入口。 |

统一使用 `RouteSpec`、JWT/API Guard、路由目录与实际 `StripPrefix` 链。新增前缀时同步 Web `src/api/hg_sign_path.js`；签名、JWT、限流和范围检查覆盖真实入口。`internal/response/hg_business_response.go` 保留默认 `HGResultModel` 的 `result`；`Accept: application/vnd.mlc.v2+json` 使用 `data`、`error`、`trace_id` 和语义 HTTP 状态。现有码包括 `MALL_STOCK_INSUFFICIENT`（1402004）、`MALL_ORDER_NOT_FOUND`（1403001）、`MALL_ORDER_STATUS_CONFLICT`（1403002）、`PAYMENT_ORDER_EXPIRED`（1501002）、`PAYMENT_IDEMPOTENCY_CONFLICT`（1503001）、`PAYMENT_REFUND_NOT_ALLOWED`（1503002）。T01 对报价改价、PIN/挑战、余额、运单/售后和结算的分支逐一做同语义/同恢复动作匹配，新增码走现有集中字典与发布差量。

### 身份与高风险操作

- **买家**：JWT 主体进入订单、银行卡、流水、物流、售后及支付尝试查询的 SQL 条件，同时校验模拟通道。对象不属于当前主体时统一按不存在表达；不接受客户端声明的付款账户、支付金额、订单状态或店铺权威 ID。
- **商家**：复用 `mall:order:read`、`mall:order:ship` 和 IAM 作用域，预约、解封、售后审核、结算读取按实际职责拆分。`commerce/module/hg_commerce_authorizer.go:19–39` 和当前订单 SQL 限店主；授权店员需在新入口解析生效 `shop` 绑定与店铺状态，SQL 绑定该店铺。`iam/hg_iam_service.go:111–138` 的通用 `Authorize` 会兜底查全局权限，资金与履约业务仍须检查店铺资格。禁止以全局管理员身份推断店铺归属。
- **模拟银行运营**：复用 IAM 权限注册、用户安全中心、TOTP 防重放和审计机制。`iam/hg_iam_approval.go:226–241` 对活动全局超管允许 IAM 自批，且当前审批动作是 IAM 授权场景；资金策略与调账使用自己的申请状态、双人审批、版本复核、业务唯一键和审计，同一人一律不可审批。T04/T11 给支付安全验证提供最小 IAM 接口；复用 `hg_iam_mfa.go` 的原语，限流在事务外，敏感操作中复核绑定并原子消费，沿用现有登录会话机制。
- **隔离与隐私**：按 T17 最新要求，虚拟卡模拟只在 `debug` 启用，使用独立于正式资金的数据库、凭据及 Kafka/Centrifugo 配置。`pre`、`prod` 保留微信和支付宝正式接口。部署必须显式选择 `isolated`、校验阶段与已加载配置匹配、核对目标库由独立运维步骤登记的部署标识；真实资金实例与普通 `pre`/`prod` 仍不装配模拟接口。启用后也可停止新开户、建单和付款，同时处理已承诺交易。运营与商家列表默认只返回必要摘要；履约期间按权限解封收件信息并审计。PIN 只在 Web 瞬时输入态与服务的受控请求中存在，不进入日志、APM、持久化请求摘要、客户端存储或事件。T04 使用已有 `golang.org/x/crypto` 的 Argon2id 库，独立 salt/pepper、限流、持久化失败计数及凭证版本；安全验证失败或限流依赖不可用时拒绝继续验证。T08 模拟物流仅接受独立授权身份；录入单号不等同揽收或签收。

### 事件、实时与任务

| 能力 | 现有代码与复用边界 |
| --- | --- |
| 事务事件 | `internal/events/hg_event.go`：`eventId/eventName/eventKey/version/traceId/requestId/timestamp/sourceService/payload`；`internal/outbox`：`outbox_event`、`SaveTx`、短租约、重试/死信。复用信封，把聚合 ID、聚合版本及必要因果字段放进版本化交易载荷；订单内按订单 ID 路由，保留事件永久业务唯一性。 |
| 现行领域事件 | `internal/events/order/created.go` 定义 `order.created`，未发现它从 Commerce 建单发出；`internal/events/commerce/` 的 `mall.product.changed` 及商品治理事件走 `commerce_catalog_inbox` 模式。这些证明可复用基建，不证明交易、支付或物流已投递。 |
| Kafka/Redis | `internal/infrastructure/kafka` 与 `internal/pkg/kafka/hg_consumer.go` 复用 franz-go、按分区提交、`PollRecords`/`AllowRebalance` 和有界停止。交易投影加独立 consumer group 和 Inbox，不把商品 Inbox 或 Kafka offset 当交易去重键；消费成功持久化后才提交。Redis 沿用现有 key、Lua、缓存失效约定，只做限流/投影缓存。 |
| 通知与 Chat | `internal/modules/notification.HGDeliver` 已支持 `trade`，`notification_event_ledger` 按事件、用户、分类幂等；`HGNotificationHints` 通过 `internal/modules/im/transport/hg_centrifugo.go` 的 `HGPublishUser` 发送 `notification.inbox.updated.v1`。买家以及权限已复核的商家成员进入各自本人频道；Web 收到提示重查主库详情。新交易事件不能带 PIN、挑战、完整卡标识或收件信息；不使用私信代发交易通知。 |
| 后台工作 | `hg_order_expiry.go` 有 debug 批量关单和正式补偿 worker，`main_mlc_project.go` 关闭 worker 再释放数据库。新模式的支付过期、预约、自动确认、结算和修复须按模式领取、租约和版本复核；关单禁止跨模式回收库存。 |
| 可观测性 | 复用已有管理面指标、Kafka lag 和 OTel 链路；ClickHouse 既有投影基建可用于 T14 脱敏统计。资金和履约状态的实际对账依据是 MySQL 业务记录，涉及账户/订单/运单的 ID 不作为指标标签。 |

## 4. Web 布局与复用

下面的路径均相对于 MLC_React。沿用 `src/components/hg_navigation/hg_route_path.jsx`、`hg_page_registry.jsx`、已认证路由、`WithNavigation` 和 `src/modules/iam/hg_iam_provider.jsx`；页面开关以服务端能力为准。现有请求链 `src/modules/net_handle/hg_net_manager_vm.jsx` → `src/api/hg_net_manager.jsx` → `src/api/HttpManagerV1.js`，保留签名、AbortController 和会话刷新；支付命令核对敏感正文的生命周期与自动重试行为，响应用稳定业务码和权威状态。

| 原型页面 | 现有页面和组件 | T12/T13 实施边界 |
| --- | --- | --- |
| 商品详情、确认订单 | `src/modules/pages/mall/hg_product_detail_page.jsx`、`hg_commerce_cart_page.jsx`、`hg_commerce_checkout_page.jsx`、`hg_commerce_debug_trade_page.jsx`，已覆盖 SKU、数量、购物车、报价交互；`src/modules/pages/user/address/hg_address_book_vm.jsx`、`hg_address_form_modal.jsx`。 | 在现有商品详情和结算交互中进入独立模拟卡能力；沿用 SKU 选择、数量组件与地址表单，保留正式 `/mall/commerce/checkout`。报价变化展示差异并须再次确认，重试携带同一请求 ID。 |
| 收银台、支付结果、本人卡 | `src/modules/pages/user/wallet/hg_wallet_recharge_page.jsx`、`hg_wallet_vm.js` 提供倒计时、结果轮询与未知结果恢复的现成模式。 | 在 `mall/` 和个人账户入口添加卡收银台、结果、本人虚拟卡/账单视图；地址、PIN、支付结果按需拉取。独立模拟标识和能力校验；PIN 弹层关闭仅清空输入，支付状态按服务端查证。金额/ID/版本按字符串精确处理。 |
| 买家列表、详情、物流及售后 | `src/modules/pages/mall/hg_mall_pending_orders_page.jsx`、`hg_mall_paid_orders_page.jsx`、`hg_mall_order_page.jsx` 与 `hg_mall_order_pagination.js` 提供有界列表和首屏/重试模式。`src/modules/pages/personal_center/order_management/hg_order_management_vm.jsx:66–267` 仍由演示数据及占位操作驱动。 | 复用表格/卡片、游标和重试交互；个人中心入口接新模式有归属校验的订单查询。新建缺失的物流轨迹与售后交互。任何后端缺失显示不可用；不使用占位 VM 作为交易数据源。 |
| 商家/运营 | `src/modules/pages/mall/hg_merchant_orders_page.jsx`，`src/modules/pages/operation_management/`，`src/modules/pages/user/user_center/hg_security_center/`；权限菜单 `src/modules/iam/hg_menu_access.js`。 | 在现有商家工作台增加模拟卡订单来源、发货抽屉及结算/售后；运营新增模拟银行、独立审批与异常工单。允许动作来自服务端权限与状态；批量操作逐单返回结果、按原命令复核。 |
| 通知、Chat、采集、测试 | `src/modules/pages/message_center/hg_message_center_vm.jsx` 有 `trade` 分类；`src/modules/iam/hg_business_realtime.jsx` 已按账号分发业务提示。`message_center/` 的 IM、`crawler_platform/`、`practice_test/` 与 Go `im`、`crawler`、`document_scan`、`test` 各有业务边界。 | 直接复用消息中心与本人实时连接。测试/运维约定供隔离模拟后台参考，物流状态不从聊天、采集结果或演示数据推断。 |

公共组件优先用 `src/components/` 下的 `HGTablePage`、`HGDropdownSelector`、`HGModalPage` 对应弹层、`hg_steps`、`hg_status_tag`、`hg_input_number`、`hg_empty_state`、`hg_loading` 与 toast。PC 还原原型的左右信息/金额布局、进度、状态反馈与轨迹，并用 `src/components/hg_theme/hg_theme_color_component.jsx` 的真实语义 token（如 `--color-primary`、`--color-success`、`--color-warning`、`--hg-color-price-red`）；断点沿 `src/modules/hg_responsive/hg_breakpoints.js` 的 768/1024。以 1440/1024、断点边界和 320px 验证明暗主题、键盘焦点与错误态；窄屏切换布局时保持同一业务状态。

## 5. 迁移与回退计划（尚未执行）

1. **预检**：在全新获准的本地隔离环境验证已有迁移后，使用 `hg_config_check --check=migration-version`、`information_schema` 和有界 `EXPLAIN` 核对版本/dirty、引擎与列/索引定义。仓库配置的通用最低版本和 Commerce 路由的 `>=98` 检查不代表已具备新 schema。使用明确的测试配置目录，禁止依赖测试代码回退到默认 debug 库。已有 `000035`/`000036` 重命名、`000038` 历史充值兼容及 `000098` `checkout_mode` 保持原义。
2. **保留原权威与新增模式**：T02 以当前迁移头之后的版本新增 DDL。推荐在隔离实例内为 `commerce_order.checkout_mode` 增加第三个值，保留 `0`（旧 Commerce debug）与 `1`（正式结算）的检查约束和既有查询；新行显式写入新模式。复用 `trade_order`、`trade_order_item`、`payment_order`、`refund_order` 和 `commerce_inventory*`。新增支付类型与绑定唯一键，并核对通用按请求/按订单查找也校验模式。`hgReserve` 的非正式分支现写入默认模式、`hgReplay` 和 `HGOrder` 现有通用查询不按模式过滤；新模式不能直接继承这些默认条件。兼容性验收双向覆盖：旧付款、收款回调、关单、发货、对账及查询不能操作新订单，新接口也不能认领旧订单。
3. **仅补缺失事实**：以订单/支付业务 ID 关联报价、加密地址快照、状态日志、支付绑定/挑战/PIN/尝试、虚拟卡、账户/复式分录、开户策略/调账、履约/运单/轨迹、售后/结算及有界任务。已有交易和渠道成功记录不批量改写为模拟卡事实。沿用 `outbox_event`，按消费职责补 Inbox。同订单关联、原支付退款、业务唯一分录、每用户首次发放和状态版本需由数据库唯一约束或锁保护。
4. **索引及数据保留**：买家列表以 `(user_id,checkout_mode[,status],created_at,id)`、商家列表以 `(merchant_id,checkout_mode[,status],created_at,id)` 的相应筛选路径做有界 `EXPLAIN`；保留旧 ID 游标，选择新模式适用索引再确定 DDL。新游标绑定用户/店铺与筛选参数，列表最多 50 条，无全表计数。现有删除用户防线按 `account`、`trade_order` 等事实检查（`hg_user_delete_queries.go`）；新增银行卡但尚未下单的用户、开卡/删号竞争、结算留存和地址密文销毁需纳入 T02/T03/T14。只为新路径建立索引，受影响列写中文 `COMMENT`；避免整表回填或依赖 DDL 整批回滚。
5. **放量与恢复**：先在独占环境走迁移和验证，保持模拟默认关闭；检查新旧二进制兼容条件后，再启用隔离模拟能力。出现故障先停止新开户、建单与支付；同一获准模拟环境保留存量查询、退款、已确认事件处理和对账。任何账不平、负余额、支付/关单双态、库存漂移或跨店访问立即停相应写入/结算并留工单。已产生交易事实后保留账本与历史，采用前向修复及可对账补偿分录。禁止使用降级版本覆盖新事实或通过手工余额更新修复。

## 6. 实施门禁、风险与验收设计

- **P0：跨通道误处理。** 现有 `SIMULATED` 管理员动作可登记到账，无虚拟卡扣款；原 `/ship` 能直接产生发货状态。新模式要求支付与虚拟账本同一事实链，默认关闭且需要部署隔离。T05–T08 检查旧入口、新入口、自动任务与 SQL 均按通道隔离。
- **P0：资金正确性与现有钱包回归。** 初次回归发现夹具将分视为同量 M 币，现行 `HGCNYRechargeBaseCoins` 校验正整数元且 1 元 = 1 枚。获准后按现行规则修正夹具、保留历史快照断言，钱包与充值 Go 回归转为通过。模拟卡余额仍与 M 币隔离。
- **P0：越权及签收/结算事实。** 现有商家详情含完整收货快照，现有 IAM 审批允许特定全局超管自批。分别核对跨买家/店员/全局管理员的权限，申请人与审批人独立，资金异常禁止结算。预约仅表明受理；签收来自可信事件，售后期间禁止确认/结算。T08–T11 验证迟到旧单号、越权、确认竞态与退款资金不足。
- **P1：热点、恢复与容量。** 商品行锁和库存行锁、同卡账户及共享 Outbox 是候选瓶颈。先验证 SKU/买家/店铺的典型与倾斜负载、库存与账户守恒、连接池等待、锁等待/死锁、p95/p99、错误率、Outbox 最老事件及 Kafka lag。以真实隔离环境、索引和硬件记录为证；千万在线/连接、峰值 RPS、亿级存量分别验收，目前均未测。
- **待定业务规则**：首期是否沿用同店模拟会员折扣、授权店员的可见/解封范围、部分退款对应取消件数与已发退货验收责任。T01 固化通道约束；在 T08/T10 编码前确认相应权限和退款规则；结算后兜底资金未获批准时，通过明确的人工异常状态结束自动流程，页面不得显示资金已退。

| 依赖顺序 | 主要开发/验证门槛 |
| --- | --- |
| T00 → T01 → T02 | 复用映射和原业务基线；再验证纯领域状态迁移、金额/币种/owner 与协议兼容；确认加法 DDL、索引/唯一键、事务回滚、幂等和 Outbox。 |
| T03 → T04 → T05 → T06 | A01–A11：并发发卡、账本平衡、冻结/PIN/凭证版本，报价变更、地址越权、同报价唯一建单、100/1000 请求场景、100 件库存最多成交预期数量；支付/关单竞争、余额竞争、提交结果未知及原 ID 恢复。 |
| T07 → T08 → T09 → T10 → T11 | A12–A17：重复/错序/断线不回退，预约、发运、可信签收、确认与自动确认，退款/结算仲裁、退款政策和真实账本；MFA、独立审批及越权。 |
| T12 → T13 → T14 → T15 → T16 | A17–A20：真实部署代理与无敏感日志的浏览器全链路，PC/窄屏键盘、刷新/多 Tab；恢复、对账、端到端与并发、容量基线及灰度回退。 |

T00 已通过钱包回归与真实 MySQL/Redis/Kafka 基线，证据见状态文档。每项先设计验收用例，再实现并运行单测、获准环境的真实集成及受影响业务回归。仅当真实验证有对应命令、结果与测试拓扑时，才记录 A01–A20 通过。
