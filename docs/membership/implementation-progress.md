# 平台会员实施与验收记录

规格见 [30_1会员等级设计.md](../30_1会员等级设计.md) 第 17.1 节和第十八节。阶段通过后再进入下一阶段。表内状态只记录实际完成的验收。

## Phase 01 工程分析与接口契约

基线为 Go `b9dbefe`、Web `304cb0b`。日常 debug 库为 `131 dirty=false`，`000132` 属于商品图片。会员数据库验收使用独立 MySQL 8.4 数据目录和 Unix socket，合成数据供测试使用。

### 工程映射与冲突处理

| 范围 | 现行入口 | 实施约束 |
| --- | --- | --- |
| 账户和 IAM | Go `internal/modules/user`、`internal/modules/iam`、`internal/pkg/hg_router`，由 `main_mlc_project.go` 装配 | 成长等级、平台付费会员、M 币、IAM 独立保存。使用 JWT 用户标识、现有签名守卫与权限目录。会员模块统一放在 `internal/modules/membership/`。历史用户按权威身份补齐初始状态，避免大表迁移回填。 |
| 既有店铺会员 | Go `000096`、`internal/modules/commerce/hg_membership.go`，Web 个人资料 `hg_memberships` 与商家权益方案 | 旧 SKU 继续绑定同店版本化方案，保留已购店铺权益和原折扣口径。平台会员套餐及权益使用独立稳定标识，商品发布权限不允许商家授予平台会员。 |
| 商品、订单、支付 | `hg_simulated_payment.go` 支持旧店铺会员虚拟履约。`hg_simulation_order.go` 的统一收银台链路当前只接受实物且必须有地址 | Phase 05 将平台套餐快照和免地址订单接入现有 MLC 银行卡付款链，保留实物地址校验及旧店铺会员路径。支付事实通过服务端交易和事件确认。四个机构渠道仍为占位，机构联调取决于实际适配器、签约产品和授权环境。 |
| 钱包 | `internal/modules/wallet`、`internal/modules/coin` | 充值继续走现有钱包和 M 币账本，充值事件不授予 EXP。只有已完成、符合规则的商品交易才参与订单成长奖励。 |
| 数据 | `migrations`、`internal/pkg/mysql/queries`、`internal/pkg/redis`、`internal/pkg/clickhouse` | MySQL 保存权威状态与流水。按真实 `users.user_id` 的长度和排序规则定义兼容的关联键。Redis 仅用于读取和限流，权益资格在交易内查权威状态。按用户索引进行游标查询，ClickHouse 用于已核验流水的分析投影。 |
| 事件 | `internal/events`、`internal/outbox`、`internal/consumer`、`internal/infrastructure/kafka` | 复用 `EventEnvelope` 和 `outbox_event`，通过稳定的事件名与版本路由。消息确认依赖 MySQL 提交，事件 Inbox 和业务唯一键各自防重。 |
| 实时与 Web | Go `internal/modules/im`、`internal/modules/notification`，Web `hg_iam_provider.jsx`、`hg_business_realtime.jsx`、`hg_router.jsx` | 复用签名请求、导航、鉴权及 `im:iam:<user>`。实时提示沿用带 `.v1` 后缀的 `event_type`，断线恢复时补读会员快照。`/member` 懒加载，公开标识按页批量加载，会员运维权限同时进入外层路由和子菜单门禁。 |

### 会员接口契约

统一前缀 `/api/v1/membership`，沿用项目现有响应信封、签名、JWT、限流和错误语义。本人接口从鉴权上下文取用户，批量接口只公开用户 ID、等级和当前会员类型。整分、EXP、流水 ID 和版本使用整数存储，超出 JavaScript 安全整数的字段使用十进制字符串。业务时间使用 UTC，区间采用左闭右开。签到日界线按独立业务配置，初始为 `Asia/Shanghai`。

| 方法与路径 | 契约 |
| --- | --- |
| `GET /me/overview`、`GET /me/profile`、`GET /levels` | 首页聚合结果含成长、付费状态、任务与权益。成长进度使用万分比，封顶等级没有下一等级。等级阈值来自 MySQL 生效配置版本。 |
| `GET /me/tasks`、`POST /me/checkin` | 读取本人任务与当天签到结果。签到日期由服务端计算，重复签到返回当天已提交事实。客户端不能提交 EXP、日期或规则版本。 |
| `GET /me/experience/ledgers` | 当前用户倒序游标，默认 20 条，探测下一页只多取一条。流水只追加，冲正引用原业务事实。 |
| `GET /me/subscription`、`GET /me/subscription/records` | 返回有效期、状态与历史游标。仅 `effective_at <= now < expire_at` 且状态有效时可以使用付费权益。 |
| `GET /me/benefits`、`POST /me/benefits/{id}/claim` | 本人权益与可领取实例。领取、核销、取消和退款由服务端按快照、归属和原业务键确认。 |
| `GET /plans`、`POST /purchase/quote`、`POST /purchase/orders` | 受控套餐 SKU、服务端报价与稳定请求号下单。冻结套餐、SKU、版本、金额、权益与有效期规则。支付状态和会员履约状态各自可查。 |
| `POST /profiles/batch` | 请求 `user_ids`，输入最多 100 条，去重后有界批量读取。仅返回已存在的用户及公开字段。 |

### 数据与事件契约

- 基础表先建立版本化等级与规则、成长快照、追加流水、每日计数、业务 Inbox。套餐、订阅及权益表随所需阶段增量迁移。初始等级与 EXP 参考规格配置种子，运营改动走版本审批。所有用户成长变更按 `user_id` 固定锁序，以 `(user_id, grant_key)` 保证首次业务发放。相同事件 ID 重投由 Inbox 拦截。
- 业务事件使用 `EventEnvelope`，会员事件以 `user_id` 为分区键。状态事件携带权威版本，成长变更携带变更前后等级和 EXP，订阅变更携带原交易关联、类型和有效期。支付、退款与通知均按各自业务键去重，不假定跨 Topic 有序。
- `user.registered` 目前仅有事件定义，注册服务调用 `repo.Insert` 后清理用户列表缓存。创建会员初始状态需要接入真实注册写路径。首期读路径通过权威用户记录识别未物化的 LV0，历史用户在首次会员写入时初始化。认证成功、内容审核和订单状态的奖励事实由对应服务发出。观看达标、实名及商评等入口须逐一确认权威来源后启用。
- 现有 IAM 审批处理的是授权与角色权限，不承接任意业务操作。会员运营高风险动作采用已有 IAM、MFA 校验及审计模型，并使会员审批、执行、重放有可追溯的业务键。
- 交易奖励仅从已确认完成的商品交易计算，并以退款累计状态计算应撤销的 EXP。重复退款事件不得重复撤销。会员履约以原订单项和已核验的支付事实入账。会员折扣及权益核销必须与订单报价校验、权益预占或使用同一权威顺序，缓存不会决定交易价格。
- 日常 debug 与隔离验收分开。机构支付、未选定的运营政策、真实数据分片迁移与生产容量各自在对应阶段确认和验证。规格里的价格、分区数和容量为建议值。

### 实施任务清单

| 阶段 | 交付 | 验收门槛 | 状态 |
| --- | --- | --- | --- |
| 01 | 工程清点、接口及事件契约、基线 | 核对 Go／Web 调用链、迁移、权限、消息、缓存及测试入口 | 通过 |
| 02 | 成长数据模型、迁移、种子和仓储 | 独立 MySQL 执行增量、回退及再应用，核对 LV0～LV6 数据、唯一约束和索引 | 通过 |
| 03 | 成长引擎、签到、个人读接口 | 阈值边界、并发 100 签到、重复 100 事件、事务回滚、流水分页 | 通过 |
| 04 | 注册/业务成长事件及退款补偿 | 真注册 LV0，服务端业务事实校验，每日/终身上限，退款补偿，消费重启 | 注册、签到、点赞和隔离订单已验证，其余成长来源仍待接入 |
| 05 | 付费套餐、虚拟订单履约和订阅 | 支付重复 100 次、并行续费、升级/过期、原路退款和履约补偿 | 已验证隔离同档闭环。跨档计价和撤销规则待确认 |
| 06 | 会员折扣、领券、运费券及核销 | 到期瞬间用权校验、报价变化、核销并发、失败回滚和退款撤销 | 待执行 |
| 07 | 运营管理、IAM、MFA、审批、审计 | 普通用户与越权管理员均拒绝，审核职责分离，审批重放无副作用 | 待执行 |
| 08 | React 会员中心、公共标识、商城与视频联动 | Go 实际接口，对比桌面/平板/手机，覆盖空态、失败、重试及授权 | 待执行 |
| 09 | 实时通知及消息中心 | 重复事件和断线重连，旧版本不得覆盖新快照，离线通知补读 | 待执行 |
| 10 | 缓存、分片、分析、归档与可观测性 | Redis 清空/故障后重建，验证有界回源、游标和分析水位，量化实际容量 | 待执行 |
| 11 | 全链路与故障压测 | 逐项核对第十八节，记录吞吐、P95/P99、错误率、测试数据量和环境 | 待执行 |

### 基线实测

- Go `go test -tags production ./internal/modules/commerce/... ./internal/modules/trade ./internal/pkg/hg_router ./migrations -count=1` 通过 6 包。
- Go 根包 `go test -tags production . -count=1` 在变更前复现两个 IM 测试失败，分别为 `TestHGIMPrivateUploadCannotSignSealedOrUnboundedObjects` 和 `TestHGIMCallTokenRechecksAuthorityAfterRoomCreation`。
- Web 在 Node `v24.7.0` 跑菜单、商城订单、收银台模型及钱包 Node 测试，47 项通过。本机未使用项目声明的 Node `20.19.0`。
- 日常 debug 库只读检查为 `131 dirty=false`。独立 MySQL 8.4.0 以 UTC、仅 Unix socket 启动，按文件顺序实际执行了 `000001`–`000132`，全部成功。此检查覆盖 SQL 执行，日常库的迁移记录未改动。

## Phase 02 成长数据库与读仓储

- `000133` 增加七个成长表，含当前等级配置指针、版本化等级及规则、用户快照、EXP 流水、日计数和消费 Inbox。LV0～LV6 的七个门槛及 12 条规则已入种子。未启用运营活动奖励，也未在迁移中更新 `users`。
- MySQL 8.4.0 独立实例实际应用 `000133`、回退后确认七张表均已移除、重新应用成功。合成数据事务中重复业务幂等键写入 0 行，回滚后剩余 0 行。
- EXPLAIN 初次选择去重索引并排序。给固定查询指定 `idx_membership_exp_user_page` 后，MySQL 使用 `range` 和 `Using index condition`，无 filesort。该结果来自小量合成数据，亿级规模等待 Phase 10–11 验收。
- `go test -tags production ./internal/modules/membership/... ./migrations ./internal/pkg/mysql/queries -count=1` 通过，覆盖等级配置缺行、版本排序、历史用户 LV0、停用规则、倒序分页和负数流水。此阶段尚未注册运行时路由。

## Phase 03 成长事务、签到与本人查询

- `GET /api/v1/membership/levels`、`GET /me/profile`、`POST /me/checkin`、`GET /me/experience/ledgers` 已实装。接口经过公共签名、JWT 和网关限流，签到只接受空请求或空对象。本人流水固定最多 20 条，带 `next_cursor`。数值字段按文档使用可安全解析的十进制字符串。
- `SERVER_ENV=debug` 且 `MLC_MEMBERSHIP_ENABLED=true` 时挂载，依赖 `000133` 和启用的 API Gateway。网关策略位于 `config/base/app.yaml`，会员未开启时跳过该策略。`MLC_MEMBERSHIP_TIME_ZONE` 默认 `Asia/Shanghai`。关闭会员开关可移除对外入口。已有数据须保留。
- 用户行锁下，权威档案、日计数、成长流水、Inbox 和 `membership.experience.changed` Outbox 同一事务。事件使用 `EventEnvelope` v1，含用户 ID、成长版本、变更前后等级和整数 EXP。此阶段在 MySQL 验证持久化，Kafka 投递与消费恢复进入后续阶段。
- MySQL 隔离用例使用 24 个连接上限，100 路并发签到及 100 路重复成长事件分别耗时约 87 ms、77 ms，均仅发放一次。达到 100 EXP 自动升至 LV1，换 EventID 重放同业务仍只发一次。同一事件 ID 改绑业务键被拒绝。故障注入令 Outbox 插入违反长度约束，快照、流水、计数及 Inbox 全部回滚，恢复后原签到成功。
- 签名和 JWT 通过实际路由组及根路由同款 `StripPrefix` 测试，数据库查询和 Redis 会话在该路由测试使用夹具。四个入口未登录返回 401，伪造身份头不能覆盖 JWT 用户。会员、路由、配置及响应包 race，定向 vet、生产标签入口构建和历史错误码兼容检查通过。

## Phase 04 成长任务与业务接入 — 已验证来源 PASS，受限来源显式阻塞

- 新增迁移 `000134`（签到日计数增加 `checkin_cycle_days`）与 `000135`（`membership_order_growth`），均在独立 MySQL 8.4 实测。
- **真实注册 LV0**：`UserRepo` 只在 `HGMembershipEnabled()` 为真时挂载会员初始化 hook；`users` 与 `membership_user_profiles`（EXP=0、LV0、当前配置版本）同 `READ COMMITTED` 事务提交。`UserService.createUser` 成功后清理缓存，回滚后 `u.ID` 不回填。真实插入、无配置回滚、开关关闭不写快照均在独立 MySQL 验证。历史用户首次写成长时按需初始化，不做全表回填。
- **连续签到与任务列表**：连续 7 个业务日签到额外发放一次 `continuous_checkin`（默认 20 EXP），漏签重置、周期完成进入下一周期。重放同日读取原日奖励与周期奖励。任务接口 `GET /api/v1/membership/me/tasks` 仅返回有权威进度来源的 `daily_checkin` 和 `continuous_checkin`，跨 UTC 自然日但同一 `Asia/Shanghai` 业务日不重复计数。日计数过期和全量索引未执行全表扫描。
- **有效点赞接入**：`video.interaction.changed` 在 MySQL 确认 `oldActive -> newActive` 且视频目标可见（`reviewing`/`published` 且公开，或已入库 BVID）时，同事务写 `HGGrowthQualified` 到业务 Outbox topic。`SourceID` 使用规范视频标识，取消后重赞命中同一 `grant_key`，不会再次计奖。会员开关关闭时行为完全不变。
- **完成订单与退款补偿**：统一收银台 `checkout_mode=2` 确认收货在原订单事务内调用 `HGRecordOrderCompletedTx` 计算整数人民币分奖励（`order_completed` 每 1000 分 +1 EXP、每日上限 200）并记录 `membership_order_growth`。退款在原退款事务内更新权威净额，按原规则版本的原奖励上限撤销对应 EXP，写入负数冲正流水而不删除原流水，并同事务投递 Outbox 事件。消费者收到 `membership.growth.order_changed` 时只核对权威版本、绝不二次加分。原隔离集成实测确认收货 25000 分入账 25 EXP、全额退款后恢复 0 EXP，重复同步 100 次 EXP 不变。
- **Kafka 消费与恢复**：新增 `membership_growth` 消费组（默认关闭，必须同时满足 `HGMembershipEnabled()` 和显式 `enabled: true`），订阅业务 Outbox 主 topic，复用现有手动位点、失败回退与 DLQ。专属 producer/consumer 测试在隔离 broker（`127.0.0.1:49195`，与日常 19092/29092/39092 隔离）实测：
  - 审查修复后仅允许已接入的 `video_like` 资格事件。独立测试连接使用会话临时 Outbox，避免派发或删除其他主题记录。真实 dispatcher 投递一条点赞事实后重复发送相同字节，检查 Kafka 已提交位点，再关闭消费者。相同消费组重启处理第二笔及其重放，两笔合计 2 条流水、2 条 Inbox、1 条日计数及 2 条状态事件。用于验收的是合成的点赞资格事件，生产端另有事务级测试。
  - 同买家连续两次确认收货、64 字符订单号全额退款重放、跨业务日上限和停用规则已复测。订单按业务键生成非空事件标识，用户缺失和权威版本异常进入死信处理。
- **明确未接入的来源**：当前代码没有权威实名核验状态/事件（`identity_verified`）、按用户记录播放时长和有效观看会话的链路（`video_watch`）、独立审核通过并发布的完整状态机（`video_publish` 在提交审核时就触发 `video.reviewed`，审核消费者返回未实现），评论无独立审核通过状态（`video_comment` 不按新建即发奖励）；资料完整性口径也未确定（`profile_complete`）。这些来源在规则种子中保留但不向 `/me/tasks` 下发虚假任务，也不会伪造事件发放。`daily_login` 生产侧因 Redis 会话与 MySQL Outbox 的跨系统一致性问题暂未接入，消费者拒绝未接入的来源。启用点赞奖励须同时开启会员模块及 `membership_growth` 消费组。

## Phase 05 付费会员与虚拟履约

- 增量迁移 `000136` 建立平台套餐、SKU 绑定、订阅快照和流水、虚拟履约五张表。六档种子用设计示例价格。只有绑定到当前套餐版本且通过商城可售、库存和价格检查的会员卡 SKU 才能报价。隔离测试绑定了本轮合成 SKU。日常库未绑定平台 SKU。
- 本人新增 `GET /plans`、`GET /me/subscription`、`GET /me/subscription/records`、`GET/POST /purchase/orders` 和 `POST /purchase/quote`，前缀为 `/api/v1/membership`。界面跳转沿用建单结果的 `paymentId`。买家、报价、库存和原始尝试仍由统一收银台核对。虚拟订单仅一件，无地址、物流或商品 EXP。
- 付款事务只将虚拟履约推进到 `PENDING`。履约成功时在同一 MySQL 事务写入订阅快照、按订单明细去重的流水、履约状态和 `membership.subscription.changed`。同档续期从原到期时刻延长。权威时间达到到期时刻，权益立即失效，到期任务仅推进持久状态。新购和退款使用原 MLC 银行卡的模拟资金。
- 初期同档退款采用按原生效周期和原订单到期快照回收剩余时长的规则。以天为购买单位，剩余正时长向上取整并以本单购入天数为上限。退款、流水和撤销同一事务，早期周期的退款不会扣减后来重新开通的周期。升级差价涉及多笔续费的剩余价值计算、原权益如何折换以及升级退款恢复次序。设计未确定口径，跨档报价及可能与已有档位冲突的扣款保持关闭。
- 独立 MySQL、Redis 使用真实 MLC 银行卡路径通过 100 次确认重放、100 次履约重放、两笔并行续费、原路退款时长撤销、订单资金对账和到期任务，并验证 VIP 到期后 SVIP 订单由履约队列开通。`000136` 在隔离库完成应用、回退和再应用。以已核验的原付款尝试重放，当前环境没有机构支付回调。另有单元测试覆盖到期瞬间档位判定与跨档拦截。
- 运行检查要求会员迁移版本至少 136 且非 dirty。`MLC_MEMBERSHIP_ENABLED=true` 时消费组可按配置启用。隔离部署继续由现有 `MLC_TRADE_SIMULATION_*` 及 MLC 银行卡开关校验。暂停新付款仍可保留只读、退款和原有履约恢复入口时，应使用模拟收银台的停新开关。日常 debug 服务及数据库未迁移或重启。

## 第十八节验收状态

| 场景 | 实际证据 |
| --- | --- |
| 注册 LV0、EXP 阈值、100 路签到、100 次成长事件 | 独立 MySQL 仓储及真实注册写入通过，成长重复投递另以隔离 Kafka 验证。 |
| 支付重放、并行续费、开通或退款 | 隔离 MLC 银行卡付款确认和虚拟履约各重放 100 次，同档续期并行累计。机构回调未联调。 |
| 到期瞬间使用权益 | 订阅有效期边界通过单元和到期任务测试。商品优惠核销尚未实装。 |
| 退款撤销 | 模拟订单退款同步撤销已发 EXP，会员卡全额退款同步撤销同档时长。跨档撤销待确认。 |
| Kafka 重启和 Go 事务失败 | 同一消费组检查位点后重启、重放防重、真实约束触发的成长写入回滚通过。 |
| Redis 数据重建、Centrifugo 断线、运营权限 | 会员投影、实时补读及运营管理尚未进入对应实施阶段。 |
| 亿级流水查询及规模压测 | 小量合成数据验证带索引的游标及并发正确性，未验证亿级数据或约定吞吐和延迟。 |

阶段 06–11 尚未进入实施。会员折扣、优惠券、运费券、会员 IAM 管理、React 会员中心、实时消息及容量治理仍待交付。本轮验证只使用隔离 debug。
