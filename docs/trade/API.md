# 隔离模拟交易 API

基础路径：`/api/v1/commerce/simulation`。以下仅列出已实现接口。沿用 MLC 的请求签名、JWT、API Guard 和响应协商；新端请求 `Accept: application/vnd.mlc.v2+json`，读取 `data`、`code`、`error`、`trace_id`。没有通过独立部署及同库登记验证时，路由不注册。货币在界面标记为模拟人民币，金额单位为分；响应中的金额、版本和业务 ID 使用十进制字符串或业务 ID 字符串。

机器可读路由和请求结构见 [Swagger 2.0 契约](swagger.yaml)，配置和存量交易恢复见 [部署手册](DEPLOYMENT.md)。默认 `Accept` 与 `*/*` 保留旧 `HGResultModel.result` 封装；下表 HTTP 状态用于已协商的 v2，客户端按业务码作恢复决策。

| HTTP / 业务码 | 含义与处理 |
| --- | --- |
| `403 / 1201003` `IAM_PERMISSION_DENIED` | 权限不足。核对当前授权范围，勿更换他人资源标识重试。 |
| `404 / 1501001` `PAYMENT_ORDER_NOT_FOUND` | 当前本人和渠道找不到支付单。原尝试找不到可返回 `1000007`；此时继续以支付单查证。 |
| `409 / 1403005`、`1403006` | 报价过期、改价或地址变化。重新报价并让买家核对快照。 |
| `409 / 1503001` | 同幂等键与已提交内容不匹配。按原命令查询，不能继续发送不同参数。 |
| `403 / 1503005`、`429 / 1503006` | PIN 错误或已锁定。清空即时输入，按权威状态决定重试。 |
| `409 / 1503007`、`1503008`、`1503009` | 挑战失效、余额不足或原卡冻结。结算仍以实际支付单状态为准。 |
| `409 / 1403007`、`1403008` | 尚未可信签收或售后阻断当前操作。刷新原订单查看允许动作。 |
| `503 / 1501003` `PAYMENT_CHANNEL_UNAVAILABLE` | 停新或支付渠道不可用。保留原单查询和售后入口，勿自动发起新尝试。 |

| 方法与路径 | 输入 | 结果与边界 |
| --- | --- | --- |
| `GET /capabilities` | 无 | `simulation`、`acceptNew`。后者关闭时保留已承诺业务的查询及恢复。 |
| `POST /bank/card/activate` | `{}` | `cardId`、`last4`、`balanceMinor`、`policyVersion`、`frozen`。每用户只有一张卡和一次初始发放；原样重试得到原卡。 |
| `GET /bank/card` | 无 | 本人卡及余额；未开卡返回 404。 |
| `GET /bank/card/entries` | `cardId`、可选 `cursor` | 本人一侧账本流水，最多 20 条；对手账户不出现在响应中。 |
| `GET /bank/pin` | 无 | 本人 `enrolled` 与 `version`，没有 PIN 或摘要。 |
| `POST /bank/pin/enroll`、`POST /bank/pin/reset` | `currentPassword`、`mfaCode`、`newPin` | 复核登录凭证，消费本人 MFA，设置六位模拟 PIN。重置推进版本，使旧挑战失效。 |
| `POST /payments/challenges` | `paymentId`、`cardId`、`channel`、`attemptId` | 新端传 `MLC_BANK_CARD` 和本次尝试号。授权绑定会话、渠道、尝试号、金额、币种、订单和 PIN 版本。120 秒内使用，且不晚于付款截止。重试返回原有效挑战，新授权使前一次未使用的挑战失效。 |
| `POST /quotes` | `productId`、`skuId`、`addressId`、`quantity` | 权威分项金额 `breakdown`、`quoteId`、两次校验用的 `priceVersion` 与截止时间；有效期五分钟。 |
| `POST /orders` | `quoteId`、`requestId`、可选 `remark`；若提供 `Idempotency-Key` 须与 `requestId` 相同 | 单次消费报价、预占库存，并返回 `orderId`、`paymentId`、`payDeadline` 与 `PENDING_PAYMENT`。价或地址变化返回 409，须重报。 |
| `GET /orders` | 可选 `status`、`cursor`；或 `orderId` 精确查单（不与游标同用） | 本人列表最多 50 条，含权威 `version`、`fulfillmentStatus` 与 `allowedActions`。游标只能用于同主体和同筛选。状态筛选基于有界扫描，空页也可能有 `nextCursor`，只在游标为空时结束。 |
| `GET /orders/detail` | `orderId` | 同次主库查询得出支付/履约事实和当前动作；额外包含本人已冻结的收货快照。其他买家或其他模式订单返回 404。 |
| `GET /order-requests` | `requestId` | 查询本人已提交的原订单结果。 |
| `POST /orders/cancel` | `orderId` | 仅本人未付单可以关闭并释放预占；同订单重复关闭返回原结果。 |
| `GET /payments/cashier`、`GET /payments/detail` | `paymentId` | 权威 `READY/PAID/CLOSED`，服务端时钟、截止、版本、金额、商品 `title`、`quantity`、累计退款 `refundedMinor`、可选售后状态 `afterSaleStatus`。已付返回实际 `channel`。收银台另返回 `card`、`pinReady`、`acceptNew` 和 `channels`。 |
| `POST /payments/confirm` | `paymentId`、`cardId`、`channel`、`challengeId`、`attemptId`、`pin` | 一次性授权与付款同事务。相同会话、渠道、卡和挑战重放原尝试返回首次结果。网络错误时使用原 ID 查询，不自动再付。 |
| `GET /payments/attempts` | `paymentId`、`attemptId` | 本人已持久化的 `SUCCEEDED/REJECTED` 和业务码；404 表示尚未读到尝试，不能据此断言未扣款。 |

收银台 `channels` 按 `config/debug/app.yaml` 排序，每项包含 `code`、`name`、`enabled`、`action`，不可用时附 `disabledReason`。MLC 银行卡可用时动作是 `PIN_REQUIRED`。支付宝 `ALIPAY`、微信 `WECHAT_PAY`、银联 `UNIONPAY`、其他银行卡 `BANK_CARD` 目前为占位，动作是 `NONE`。旧端可在签发时同时省略 `channel` 和 `attemptId`，确认时省略 `channel`。新端两次请求必须使用同一渠道和尝试号，若提供 `Idempotency-Key`，须与 `attemptId` 一致。原会话失效后可用本人身份查询结果，不能跨会话重放确认。

旧 Commerce、M 币和钱包 API 保留原签名与响应语义。PIN 和动态码只出现在有界请求正文，不能写日志、URL 或持久化请求摘要。错误码增量见 [`../error-codes.v3.delta.json`](../error-codes.v3.delta.json)。

## 正式结算渠道预留

仅 `SERVER_ENV` 与加载配置同为 `pre` 或同为 `prod` 时使用 `/api/v1/commerce/checkout`。`GET /capabilities` 返回 `enabled`、`coins`，在部署已提供正式网关时另含 `channel`（`WECHAT` 或 `ALIPAY`）。前端据此显示微信支付或支付宝支付。尚未配置网关时返回 `enabled=false`，不接受新正式订单或换用虚拟卡。

| 现有正式 API | 受信任的渠道适配器契约 |
| --- | --- |
| `POST /preview`、`POST /orders` | 由服务端核价，绑定商户、币种、金额和部署渠道。 |
| `POST /orders/payment` | `HGFormalGateway.HGStart` 使用原支付 ID 请求渠道，只允许白名单内的 HTTPS 托管付款页。 |
| `POST /orders/refresh`、`POST /orders/cancel` | `HGCheck` 向渠道查证并按需关闭；异渠道、商户、金额或支付 ID 不匹配时不得入账。 |
| `POST /orders/refund` | `HGRefund` 以原支付和稳定退款单 ID 执行原路全额退款。 |

`internal/modules/commerce/hg_checkout.go` 保留 `HGFormalCheckoutConfig` 和 `HGFormalGateway`。当前每个实例只允许注入一个正式适配器；支付中和退款中的订单不能通过切换渠道接管。上线前仍需对接微信或支付宝的商户凭据、渠道验签、查单及退款实现，并在对应沙箱联调。本次没有启用真实收款。

## 状态通知

debug 模拟实例未指定消费组时，默认以部署 ID 区分专用模拟投影组。也可以在 `kafka.business.consumers.commerce_simulation` 显式设置 `enabled: true` 和独立的 `group_id`，省略 `topics` 时复用 `kafka.business.topics` 的首项。事务 Outbox 中 `mall.sim_trade.changed` 按 `orderId` 路由，消费者从主库读取当前事实，Inbox 去重并只提高投影版本。两个写入阶段可重放：先按事件、本人和类别幂等入现有站内信，再持久化消费 Inbox 和版本投影。

站内信 `category=trade`，`targetType=sim_trade`，`targetId` 为订单 ID。Centrifugo 复用既有私有用户频道，`notification.inbox.updated.v1` 只含事件类别，无订单号、状态值或正文。客户端收到提示、断线重连或返回可见页时重查本人权威接口；收件箱偏好或网关故障不影响订单事实。

## 模拟履约

商家接口沿用 `mall:order:read` / `mall:order:ship` 和现有活动店主资格；所有查询和命令绑定实际店铺。普通详情只返回订单摘要。需要收货原文时单独授权并审计，范围仅限已付款、未揽收、未冻结的本店订单。

| 方法与路径 | 输入 | 结果与边界 |
| --- | --- | --- |
| `GET /merchant/orders`、`GET /merchant/orders/detail` | `shopId`、可选 `cursor`、履约 `status` 或 `orderId` | 本店已付订单；详情需 `orderId`。列表游标绑定店主、店铺和筛选，空页可能仍可续读。无支付凭证及收货原文。 |
| `GET/POST /merchant/pickup-point` | GET `shopId`；POST `shopId`、`label` | 读取或保存本店唯一模拟取件点；仅模拟仓库标签。 |
| `POST /merchant/fulfillment/receiver` | `shopId`、`orderId` | 按履约权限限时解封冻结收货信息，MySQL 记录访问审计。 |
| `POST /merchant/fulfillment/pack`、`/pickups`、`/pickups/cancel`、`/waybills` | `shopId`、`orderId`、`version`、`requestId`；预约另传 `windowStart`、`windowEnd`，撤销传 `shipmentId`，手工传 `waybillNo` | 预约先持久化 `PICKUP_REQUESTED`，后台写入 `WAIT_PICKUP` 或 `PICKUP_FAILED`。录单只到 `WAIT_PICKUP`。原命令重放返回原运单代次；撤销保留历史及原运单号，不可重新认领号码。 |
| `GET /orders/logistics`、`GET /merchant/orders/logistics`、`GET /ops/logistics` | `orderId`、可选 `cursor`；商家加 `shopId` | 买家本人、本店和授权模拟承运商分别查询。返回有效运单和有界倒序轨迹，未预约时 `shipment=null`。 |
| `POST /ops/logistics/events`、`POST /integrations/logistics/events` | `eventId`、`shipmentId`、`carrierCode`、`waybillNo`、`type`、`occurredAt` | 两者均要求 `mall:sim_logistics:write`；渠道回调另要求独立签名。支持揽收、运输、派送、签收。重复事件同内容幂等；旧代次迟到只留审计，不推进当前包裹。 |

物流渠道只在独立部署下响应签名有效的请求。`MLC_TRADE_LOGISTICS_KEY_HEX` 是专用 32 字节密钥。`X-MLC-Logistics-Timestamp` 为十进制 Unix 秒，服务端接受前后 300 秒；`X-MLC-Logistics-Signature` 为 HMAC-SHA256 十六进制，签名数据为 `MLC_SIM_LOGISTICS_V1`、换行、时间头、换行、原始 JSON 字节。原始签名、地址、快递动作凭证不写入事件或日志。当前仅支持内部模拟承运商和手工登记，不连接实际承运商。

## 确认收货与店铺结算

| 方法与路径 | 输入 | 结果与边界 |
| --- | --- | --- |
| `POST /orders/confirm-receipt` | `orderId`、`version` | 本人当前运单可信签收、且无售后门禁时确认收货。重复确认返回同一终态，过期版本在首次确认前返回冲突。订单 `COMPLETED` 时结算可仍为 `ELIGIBLE`。 |
| `GET /merchant/settlements` | `shopId`、可选 `cursor` | 本店最多 50 条结算流水，金额为分；`SETTLED` 才表示店铺收到模拟款项。 |

`MLC_TRADE_AUTO_CONFIRM_SECONDS` 默认 `604800`（七天），`MLC_TRADE_SETTLEMENT_DELAY_SECONDS` 默认 `0`，分别在可信签收、实际确认时冻结。后台与买家共用同一确认命令，按有界索引处理到期任务。担保原始付款与余额核对通过、且售后未冻结时，以独立复式交易将净款拨入该店铺的模拟子账户；按订单散列到 64 个子账户，避免一个公共担保或商家行串行化。

## 模拟售后与退款

| 方法与路径 | 输入 | 结果与边界 |
| --- | --- | --- |
| `POST /orders/after-sales` | `orderId`、`requestId`、`quantity`、`reason` | 按成交单价及请求件数核算金额，一单最多一张待处理工单。未揽收有效运单撤销后冻结履约、确认及待结算。 |
| `GET /orders/after-sales/detail` | `afterSaleId` | 本人 `REQUESTED / WAIT_RETURN / REFUND_PENDING / REFUNDED / REJECTED / MANUAL_REVIEW`；只有 `REFUNDED` 带实际 `refundId`。 |
| `GET /merchant/after-sales` | `shopId`、可选 `cursor` | 本店有界售后列表。 |
| `POST /merchant/after-sales/review` | `shopId`、`afterSaleId`、`version`、`requestId`、`decision`；退货验收加 `proofRef`，拒绝加 `reason` | 本店 `mall:after_sale:review` 允许 `approve`、`receiveReturn` 或 `reject`，已揽收先待退货，再由店主核验内部工单编号。 |
| `GET /ops/after-sales/detail` | `afterSaleId` | 具备 `mall:sim_trade:read` 的运营按工单核对，仅返回有限业务信息。 |

退款原路退入原虚拟卡账户，原付款仍为 `PAID`。部分退款只回补对应件数，`remainingQuantity` 用于剩余履约；未完成订单全额退款后为 `REFUNDED`，已确认收货的历史仍是 `COMPLETED`。已结算、担保金额不符或库存事实不足则转 `MANUAL_REVIEW`，记录异常原因，不自动拨付或修改原账。

## 虚拟银行运营

| 方法与路径 | 输入 | 结果与边界 |
| --- | --- | --- |
| `GET /ops/bank/cards` | 可选 `userId` 或 `last4`、`cursor` | `mall:sim_bank:read`；最多 50 条，只返回内部标识、尾号、模拟余额、账本与风控版本。 |
| `GET /ops/bank/entries` | `accountId`、可选 `cursor` | 单个模拟买家账户流水，访问审计；最多 20 条。 |
| `GET /ops/bank/policy`、`GET /ops/bank/approvals`、`GET /ops/bank/approvals/detail` | 队列可选 `status`、`cursor`；详情传 `approvalId` | 当前开户策略、待审及历史裁决；这三项读取均审计。 |
| `POST /ops/bank/approvals` | `kind`、`accountId`、`ticket`、`reason`、`valueMinor`、`flag`、`expectedVersion`、`expectedControlVersion`、`requestId`、`currentPassword`、`mfaCode` | 活动全局超级管理员另需 `mall:sim_bank:request`。`ADJUST` 是非零正负增量，不传 `flag`；`POLICY` 不传账户、风控版本为 `"0"`；`FREEZE` 金额为 `"0"`。后两项 `flag` 表示是否启用开户或冻结。 |
| `POST /ops/bank/approvals/decide` | `approvalId`、`requestId`、`decision`、`currentPassword`、`mfaCode` | 独立活动超级管理员另需 `mall:sim_bank:approve`。只能 `approve` 或 `reject`；申请过期、目标版本改变或申请授权失效进入 `STALE`。 |

审批有效期 24 小时，增量绝对值上限 5,000,000 分，开户策略用 0–5,000,000 分的版本快照。审批资金变更与 MFA 消费、持久幂等、复式分录、审计及通知 Outbox 同事务；原命令重放可查询原终态。TOTP、密码不写入审计、事件或请求摘要。冻结推进单独的风控版本，仍可接收原路退款。迁移只登记权限定义。debug 部署脚本为内置超管补齐模拟卡读取、承运商登记和售后核对；模拟银行申请、审批与商家审核仍独立授权。正式资金部署无模拟路由。

## 对账异常

`GET /ops/reconcile/cases` 需要 `mall:sim_trade:read`。可传 `cursor`；每页最多 50 条未复核恢复的异常，返回 `items`、`nextCursor` 和站点受理能力 `channels`。每条异常含 `scope`、`subject`、`reason`、`firstAt`、`lastAt`。`subject` 是该范围的内部业务主键；`EVENT` 使用 Outbox 的内部行号。异常由数据库事实确认，接口不接受直接关闭或修改账本。待处理订单存在资金、库存或履约差异时暂停相关结算；关联账户差异同时暂停相应拨款和调账。恢复与告警见 [RECONCILIATION.md](RECONCILIATION.md)。
