# 模拟交易验收记录

以下命令在本机隔离实例运行，`production` 是 Go 构建标签；测试进程仍使用 `SERVER_ENV=debug`。本记录不代表在正式资金环境启用模拟、部署真实承运商或已完成千万在线验收。真实浏览器、接口/域层集成和 UI 夹具结果分别记录。历史阶段和命令入口见 [IMPLEMENTATION-STATUS.md](IMPLEMENTATION-STATUS.md)。

## 资金及流程验收

| 案例 | 状态 | 实测核对点 | 用例 |
| --- | --- | --- | --- |
| A01 | PASS | 100/1000 并发开户均只发放 `5000000` 分，一卡、两条平衡分录 | `TestHGSimBankActivationMySQL` |
| A02 | PASS | 非本人卡、订单及物流读取拒绝；非本店无履约，买家无银行和商家入口 | `TestHGSimBankActivationMySQL`、`TestHGSimBuyerOrderPagesMySQL`、`TestHGSimFulfillmentAndTrackingMySQL`、`TestHGSimStaffBrowserHTTPMySQL` |
| A03 | PASS | 权威 SKU 快照、改价和地址变化重报、数量及本人归属 | `TestHGSimQuoteReplayCancelMySQL` |
| A04 | PASS | 100/1000 次同一原建单请求对应同一订单和支付单，库存只预占一次 | `TestHGSimCreateSameRequestConcurrencyMySQL` |
| A05 | PASS | 同 SKU 100 件，1000 请求；100 成功、900 售罄；库存 `0/100/0` | `TestHGSimInventoryConcurrencyMySQL` |
| A06 | PASS | `599900` 分从虚拟卡扣至 `4400100` 分，担保同增、两分录净额零 | `TestHGSimPaymentAtomicMySQL`、`TestHGSimBuyerBrowserHTTPMySQL` |
| A07 | PASS | 100 个相同原支付尝试争用，仅一笔扣款 | `TestHGSimPaymentAtomicMySQL` |
| A08 | PASS | 同卡跨订单余额不足与并发竞争，只允许其中一单扣款 | `TestHGSimPaymentAtomicMySQL` |
| A09 | PASS | 错误 PIN、连续失败锁定、挑战会话/版本/时效、重置版本、真实 MFA 设置 | `TestHGSimPINFailuresMySQL`、`TestHGSimChallengeBinding`、`TestHGSimBuyerBrowserHTTPMySQL` |
| A10 | PASS | 支付与关单只取一个终态、未付过期释放、提交前回滚 | `TestHGSimPaymentAtomicMySQL` |
| A11 | PASS | 成功建单和付款后实际截断 HTTP，刷新及另一标签查证，同一购买仅扣一次 | `TestHGSimBuyerBrowserHTTPMySQL` |
| A12 | PASS | 仅已付本店可打包/预约，重复认领、超时复约与地址审计 | `TestHGSimFulfillmentAndTrackingMySQL`、`TestHGSimStaffBrowserHTTPMySQL` |
| A13 | PASS | 双层 HTTP 签名、权限拒绝、缺签、过期、正文改动、运单号不符；旧代次只留审计，乱序不回退，同 ID 异内容冲突，原事件重放不推进版本 | `TestHGSimStaffBrowserHTTPMySQL`、`TestHGSimFulfillmentAndTrackingMySQL` |
| A14 | PASS | 未签收或售后冻结拒绝；自动与手动竞争只完成一次 | `TestHGSimReceiptAndSettlementMySQL`、`TestHGSimStaffBrowserHTTPMySQL` |
| A15 | PASS | 真实分录、担保归零、退款按件/原卡、结算与退款竞争、已结算进人工；停新仍可查已付并退款 | `TestHGSimReceiptAndSettlementMySQL`、`TestHGSimRefundAndSettlementMySQL`、`TestHGSimReconcileHoldsAndResumesMySQL` |
| A16 | PASS | 独立超管 MFA，禁止自批、负余额及重复调账，初始化策略只影响之后的新卡 | `TestHGSimBankSeparateApprovalMySQL`、`TestHGSimStaffBrowserHTTPMySQL` |
| A17 | PASS（连接与消费者恢复） | Outbox 保存原字节、Kafka 传输错误、DB 连接故障不越过位点，真实 broker/Centrifugo 接管补读；Redis 重连恢复原挑战；账实复核后才结算 | `TestHGSimProjectionKafkaMySQL`、`TestHGSimPaymentAtomicMySQL`、`TestHGSimReconcileHoldsAndResumesMySQL`；基础设施进程重启及共享 SKU 历史全量合账见下方未验证范围 |
| A18 | PASS（Chrome） | 买家与商家/运营、320/390/768/1024/1440px、键盘、错误、响应丢失、刷新、双标签、PIN 不留存 | 两个 Browser 用例及 React `tests/responsive/hg_browser_interactions.mjs`；iOS Safari 真机 `NOT_RUN` |
| A19 | PASS（定向） | 旧商城、正式支付适配器、M 币钱包、通知、路由和新旧错误封装回归 | 定向 Go/Node/Chrome；已独立复现的既有导航测试故障见实施记录 |
| A20 | PASS（基线） | 单机阶梯、短稳态混合、库存突刺、真实 SQL 游标计划、连接池与 KDF 限流 | `TestHGSimCapacityBaselineMySQL`、`TestHGSimInventoryConcurrencyMySQL`；亿级数据 `NOT_RUN` |

## 单机容量采样（2026-12-23）

Apple M2 Pro（10 逻辑核、32 GiB RAM），macOS 同机运行 Go 1.26.4 单进程、MySQL 8.4.0 和 Redis 7.2.7；连接池 12，业务事务 `READ COMMITTED`，KDF 并发 4。负载生成在 Go 服务层，含 SQL、事务以及付款的 Redis 和 PIN 验证；未计入 HTTP 网关、JWT、后续队列投影或浏览器。真实浏览器复测与容量分开。此次容量用例在 12 个 SKU、24 名买家中新增 1672 笔，另有独立热点 SKU 的 100 笔成功订单；工具核对时隔离库累计 4199 笔模拟订单、115 条库存、768 条模拟分录，含此前夹具。

| 路径 | 并发 / 样本 | 完成 / 秒 | p95 / p99（ms） | 成功 / 业务拒绝 | 提交 / 行锁等待 / 池等待次数 |
| --- | ---: | ---: | ---: | ---: | ---: |
| 报价＋建单 | 1 / 480 | 408.4 | 3.25 / 4.11 | 480 / 0 | 480 / 0 / 0 |
| 报价＋建单 | 8 / 480 | 758.6 | 18.17 / 27.40 | 480 / 0 | 480 / 51 / 0 |
| 报价＋建单 | 32 / 480 | 843.0 | 58.88 / 71.25 | 480 / 0 | 480 / 206 / 2802 |
| 本人订单第二页 | 8 / 1200 | 10002.7 | 1.55 / 3.35 | 1200 / 0 | 0 / 0 / 0 |
| 80% 翻页＋20% 报价建单、10.017 秒 | 8 / 800 | 79.9 | 14.65 / 18.70 | 800 / 0 | 160 / 0 / 0 |
| 虚拟卡确认 | 1 / 24 | 7.6 | 135.23 / 142.75 | 24 / 0 | 24 / 0 / 0 |
| 虚拟卡确认 | 4 / 24 | 26.2 | 175.83 / 185.92 | 24 / 0 | 24 / 4 / 0 |
| 虚拟卡确认 | 16 / 24 | 83.8 | 152.35 / 156.59 | 5 / 19 限流 | 5 / 2 / 51 |
| 单 SKU 库存突刺 | 1000 / 1000 | 2487.9 | 389.06 / 398.94 | 100 / 900 售罄 | 未分项采样 / 未分项采样 / 1088 |

各阶段非预期错误 `0%`，隔离实例死锁全局计数 `0 → 0`。延时含拒绝样本；16 路付款限流率 `79.17%`、实际成功约 17.5 笔/秒，19 笔保留原尝试且可顺序重试，重试不计入测时。库存突刺的售罄率为 `90%`。32 路报价建单的连接池等待累计约 10.40 秒，库存突刺累计约 262.77 秒，属于各请求等待之和。32 路相对 8 路吞吐增幅有限，延迟和池排队增长；同一 SKU 与 KDF 均须按实际流量约束入口并发。

`EXPLAIN ANALYZE`：本人列表以 `idx_commerce_buyer_mode_cursor` 反向取 51 条后联查，返回候选耗时 0.534 ms；商家列表以 `idx_commerce_sim_active_shop` 反向范围取 51 条，再各点查 51 次，耗时 0.394 ms。商家实付 72 笔，API 分页 50＋22；修正前优化器会先读取本店履约行，修正后由限页结果驱动。耗时是单次 SQL 观测。

投影单独使用隔离 Kafka 3.7.1（一 broker、一分区、副本数 1）及 Centrifugo 6.2.4。消费接管时 broker 实测提交位点 `1 → 5`、lag `4 → 0`，从四条待补记录开始发布到位点提交为 115 ms；无长期事件流或多分区压测。

## 复跑命令

容量命令在 MLC_GO 根执行。`HG_TRADE_FIXTURE_CONFIG` 是已迁至 `000131` 的独占 debug 配置根；`HG_TRADE_FIXTURE_REDIS` 是隔离回环 Redis，不能用默认实例。从应用账号测请求，死锁全局值应由有读权限的隔离监控连接在测试前后单独采样，无须为应用加权限。

```bash
# 去掉本机日常库密码继承，显式选独占配置和压力开关，由 Go 用例产生有界测试交易。
env -u MLC_DEBUG_MYSQL_PASSWORD SERVER_ENV=debug MLC_COMMERCE_INTEGRATION=1 MLC_SIM_TRADE_CAPACITY=1 MLC_COMMERCE_TEST_CONFIG_DIR="$HG_TRADE_FIXTURE_CONFIG" MLC_COMMERCE_TEST_REDIS_ADDR="$HG_TRADE_FIXTURE_REDIS" go test -tags production -count=1 -v -timeout=110s -run '^TestHGSim(CapacityBaselineMySQL|InventoryConcurrencyMySQL)$' ./internal/modules/commerce
```

正确性验证使用实施记录中的隔离变量并开启 `-race`，容量测时不启用 `-race`。两个包的真实测试共用单例部署登记，同一个库上须分开执行。

## 发布边界

测试物流仅为 `MLC_DEMO` 与手工模拟运单。`NOT_RUN`：基础设施进程中断及主从切换、生产硬件上的亿级代表性数据及长稳压测、共享 SKU 跨历史渠道全量合账、真实承运商及 iOS Safari 真机。资金或库存发现失衡时按 [对账和恢复](RECONCILIATION.md) 停止新增承诺并核对相关单据。
