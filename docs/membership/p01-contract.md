# MLC-0107 会员 API 与事件契约草案

本草案对应《MLC-Membership-TechSpec》§3.3、§6、§7、§9、§10 和《MLC-Membership-Implementation-Tasks》MLC-0107。现行接口以 [会员路由](../../internal/pkg/hg_router/hg_route_membership.go) 和 [成长处理器](../../internal/modules/membership/handler/hg_growth.go) 为准。草案供后续接入、客户端联调和离线合同测试使用。

## HTTP 与页面

基础路径 `/api/v1/membership`。默认 `HGResultModel` 使用 `result`，显式请求 `Accept: application/vnd.mlc.v2+json` 时 `HGBusinessEnvelope` 使用 `data`。失败时 v2 返回七位业务码、`error`、`trace_id` 及 `data: null`。客户端按 HTTP 状态和稳定错误键处理。旧接口继续使用既有错误映射。

| 页面 | API 相对路径 | 数据约束 |
| --- | --- | --- |
| `/member` | `GET /me/overview`、`GET /me/sync` | 计划聚合 `growth`、`subscription`、`daily`、`benefits`、独立 `versions` 和 `as_of`。依赖失败时标明不可用或返回 503。断线后按版本补读。 |
| `/member` | `GET /me/profile`、`GET /levels` | `HGProfile` 沿用 `level`、`level_name`、`experience`、`version`、`config_version`。LV6 的 `next_level` 和 `next_level_exp` 为 null，`remaining_exp` 为 `"0"`，`progress_bps` 为 10000。 |
| `/member/tasks` | `GET /me/tasks`、`POST /me/checkin` | `HGTask` 列表。签到正文为 `{}`，日期由权威时钟按 Asia/Shanghai 计算。`HGCheckIn` 保留 `earned_exp`、`ledger_id` 和连续签到字段，增补 `checked_in`、`experience`、`level`。当日重放 `replay=true`，返回原奖励和最新快照。 |
| `/member/growth/history` | `GET /me/experience/ledgers` | `HGExperiencePage` 保留 `ledger_id`，完成编号后追加用户内 `seq`。冲正用负 `delta` 及 `original_ref` 指向原流水。按用户倒序读取，游标不透明，末页 `next_cursor=""`、`has_more=false`，空页 `items=[]`。 |
| `/member/subscribe` | `GET /plans`、`POST /purchase/quote`、`POST /purchase/orders` | `HGQuoteRequest` 指定套餐、动作和协议版本。`HGQuote` 冻结报价和策略版本，升级保留原 VIP 到期时间。`HGCreateOrderRequest` 确认报价和协议，`HGOrder` 以 `fulfillment_status` 体现履约阶段。收银台按支付引用查询。 |
| `/member/records` | `GET /me/subscription`、`GET /me/subscription/records`、`GET /purchase/orders/{order_id}` | 计划按本人订单读取付款和履约事实。现有 `GET /purchase/orders` 是本人订单列表。 |
| `/member/benefits` | `GET /me/benefits`、`POST /me/benefits/{id}/claim` | 计划按权益实例展示有效期、剩余额度、领取状态和外部发放结果。 |
| 用户徽章 | `POST /profiles/batch` | 计划按 `user_ids` 去重，最多 100 人。`HGPublicProfile` 仅公开 `user_id`、`level`、`membership_type`。 |

HTTP 字段沿用 snake_case。整数 EXP、金额分、版本、序号和流水 ID 使用十进制字符串，用户 ID 保留原始字符串。等级、天数、任务次数和进度基点使用数字。时间按 UTC 毫秒归一后输出 RFC3339。分页草案 `limit` 默认 20、上限 100，范围查询需设时间窗，现有成长流水每页最多 20 条。个人快照、报价和履约状态使用私有缓存策略，禁止共享缓存。

## 身份与权限

现有 11 个会员路由通过 `RouteSpec`、API Guard 和 JWT 校验，处理器使用 `hg_context.CurrentUserID`。后续写接口以同一认证主体核验报价、订单、权益和流水归属。正文限定已声明字段，拒绝客户端提供用户身份、成长值、业务日、价格或权限。缺少有效会话返回 401，确定越权返回 403，授权服务不可用返回 503。

内部成长事件只接受受信服务和已校验的业务事实。生产方在业务事务内写 Outbox，消费侧核对服务、事件类型、版本、用户分区键、规则与来源的对应关系。调用方身份从受信上下文取得，内部命令另带业务键、场景和来源引用。支付、退款、权益核销由所属服务确认。事件中的 `sourceService` 仅用于校验和审计，服务身份须由受控调用链或消息来源验证。

`/operation/membership/*` 的管理接口按 IAM 权限、平台或商家作用域、目标归属及资源状态逐项判断。`membership:level:read`、`membership:level:update` 控制等级读写。规则和任务分别按 `membership:rule:read`、`membership:rule:create`、`membership:rule:update` 校验。提交、审批、发布、停用各用独立的 `membership:rule:submit`、`membership:rule:approve`、`membership:rule:publish`、`membership:rule:disable`。人工调分、赠送、撤销和重试须核验相应权限、MFA 和审批工单。申请人与审批人分离。审计记录操作人、审批人、作用域、前后变化、原因、请求追踪和结果。上述管理权限属于后续 IAM 接入草案。

## 幂等与授权摘要

新写接口使用唯一 `Idempotency-Key`，`dto.HGIdempotencyKey` 接受 1 至 128 个 ASCII 字符 `[A-Za-z0-9_.:-]`。缺失、重复、空白、逗号拼接、非法字符和超长返回 `MEMBERSHIP_INVALID_ARGUMENT`。兼容正文 `request_id` 时要求逐字节相同，受既有收银台的 1 至 64 个 `[A-Za-z0-9_-]` 限制。当前建单接口使用旧正文标识。

`HGQuoteRequest.HGQuoteIdentity` 和 `HGCreateOrderRequest.HGOrderIdentity` 接收 HTTP 头及认证用户，返回请求键和 32 字节摘要。摘要使用 `model.HGRequestDigest`，按 `membership.request.v1`、规范用户 ID、操作名及下列字段顺序编码。

| 操作名 | 有效字段 |
| --- | --- |
| `purchase.quote` | `plan_code`、`action`、`agreement_version` |
| `purchase.orders` | `quote_id`、`agreement_version` |
| `me.checkin` | 空对象，无业务字段。另以用户及业务日唯一约束签到。 |

字段从严格解析且已校验的请求提取。路径资源 ID、审批工单和预期版本等会改变业务结果的参数必须纳入各自操作的摘要。JSON 排版、字段顺序、追踪信息、幂等头、兼容 `request_id` 和凭据均排除。原始幂等键作为定位条件独立保存。

调用方在同一事务中按认证用户、操作及请求键读取已持久化记录。建单使用 000138 的 `(user_id,request_key)` 唯一约束。命中后调用 `model.HGCheckReplay(stored, incoming)`，一致时返回已保存结果或处理中状态，异载荷返回 `MEMBERSHIP_IDEMPOTENCY_CONFLICT`（HTTP 409），记录脱敏审计且禁止自动换键重试。缺失或异常长度的摘要返回 503，须先核实权威事实。并发插入冲突后重读已提交记录再比较。永久授权和建单请求键随业务事实保留。辅助函数只计算和比较摘要，持久化及事务边界由业务仓储负责。

`model.HGGrantKey` 按 `membership.growth.grant.v1`、规范用户 ID、规则编码、`dedup_policy`、来源 ID、业务日顺序生成永久授权键。每个字段含作用域均使用 UTF-8 字节长度的 8 字节大端前缀，后跟原始字节，整体取 SHA-256。空维度编码为零长度。`user_lifetime` 忽略来源和日期，`user_date` 保留日期，`source_id` 保留来源，`source_date` 同时保留二者。规则版本、消息 ID 和 Kafka 位点不参与。旧仓储的流水键沿用原编码，接入新表时需先核实旧授权去重记录。

`model.HGQualifiedPayloadDigest` 对可信资格事实按 `membership.growth.qualified.v1`、用户、规则、来源类型、来源 ID、发生时间 Unix 毫秒、合格整数分生成摘要。时间及金额采用十进制文本。Inbox 以用户、消费者和事件 ID 定位，再校验载荷。业务授权另按 `grant_key` 去重。业务日与规则版本取自权威发生时间，按规则确定奖励。

## 事件协议

沿用 `events.EventEnvelope` v1，外层 `eventId`、`eventName`、`eventKey`、`version`、`timestamp`、`sourceService`、`payload` 和可选 `traceId`、`requestId`。`timestamp` 为 Unix 毫秒，`eventKey` 为权威用户 ID。重投使用原 Outbox 事件 ID，未知版本先持久化隔离。消息排除敏感身份资料和支付凭据。

| 事件名 | 载荷草案 |
| --- | --- |
| `membership.growth.qualified` | 复用 `HGGrowthQualified` 的 `userId`、`ruleCode`、`sourceType`、`sourceId`、`occurredAt`、`spendCent`。 |
| `membership.experience.changed` | `HGGrowthLedgerChanged` 复用 `HGGrowthChanged`，追加十进制字符串 `ledgerSeq`。旧消息缺少序号时按未编号处理。 |
| `membership.level.upgraded`、`membership.level.downgraded`、`membership.level.recomputed` | `HGLevelChanged` 携带 `userId`、`oldLevel`、`newLevel`、`growthVersion`、`levelConfigVersion`。跨级只记录起止等级，纯配置重算允许无流水。 |
| `membership.growth.order_changed`、`membership.subscription.changed` | 沿用现有订单和订阅事实，消费者按权威版本补读。 |

## 错误字典与验证

[会员错误增量](../error-codes.v4.delta.json) 和 [000140](../../migrations/000140_membership_error_codes.up.sql) 登记 14 个失败原因。模块 24 的子模块 00、01、02、03 对应通用、成长、购买和权益。`MEMBERSHIP_BENEFIT_NOT_ELIGIBLE` 固定为资格拒绝 403，版本冲突使用 409。限流和暂时不可用标记可恢复，写请求仍须遵守幂等条件与重试预算。重复签到使用 HTTP 200 和 `replay=true`，异步受理使用 HTTP 202 和履约状态，两者业务码均为 200。

离线核对命令如下。目录测试校验历史快照、各版增量、Go 字典、SQL 种子及 000140 回退编号。合同测试覆盖双信封、大整数、同键异载荷、四种授权策略和事件兼容。数据库迁移与真实投递另行验收。

```bash
go test -tags production -count=1 ./cmd/hg_error_catalog ./internal/response/... ./internal/modules/membership/model ./internal/modules/membership/dto ./internal/modules/membership/handler ./internal/events/membership
go test -tags production ./internal/pkg/hg_router -run '^TestHGMembership(RouteCatalogGuardAndRootPrefix|TasksRouteGuardAndView)$' -count=1
go run ./cmd/hg_error_catalog -baseline docs/error-codes.v1.json > /dev/null
go run ./cmd/hg_error_catalog -baseline docs/error-codes.v4.delta.json > /dev/null
```
