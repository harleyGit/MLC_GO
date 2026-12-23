# 模拟交易对账与恢复

独占实例完成 `000131` 后启用。每两秒轮转一个范围；一次最多检查 24 单、64 个账户/交易或 64 条共享 Outbox。游标与工单同事务提交，进程或 MySQL 连接中断后从上次提交位置继续。不同实例通过扫描范围行锁协调，失败留原游标。轮扫周期取决于实际积压、历史规模与查询时延。

| 范围 | 判断 | 处理 |
| --- | --- | --- |
| `ORDER` | 统一交易、模拟扩展、虚拟卡支付及版本审计，单笔库存预占状态/数量与库存下限，原付款及退款双腿、担保与结算、确认和有效运单可信签收 | 订单锁内再次复核，疑似漂移在原单持久化工单，相关结算等待复核 |
| `ACCOUNT` | 当前账户版本、最新余额分录、零版本起始事实 | 暂停关联结算和调账，保留权威余额与流水 |
| `LEDGER` | 扣减和增加两腿、账户归属、金额等式和前一版本余额链 | 暂停涉及的账户；核对首个异常版本和业务唯一键 |
| `EVENT` | 死信，超过 60 秒的未投递事件，已开启投影消费者时已投递但尚无 Inbox 记录 | 恢复投递及消费；正常短暂延迟不构成资金异常 |

## 处理步骤

1. 从管理网 `/metrics` 确认 `mlc_sim_reconcile_open_cases`（最多采样至 1001）、`mlc_sim_reconcile_errors_total` 和 `mlc_sim_reconcile_last_success_timestamp_seconds`，并用 [`GET /ops/reconcile/cases`](API.md#对账异常) 取具体工单。告警定义在 `deployments/monitoring/rules/mlc-simulation-trade.rules.yml`。
2. 账实差异先关闭 `MLC_TRADE_SIMULATION_ACCEPT_NEW`；保留注册、原有密钥、查询、售后、物流、对账和恢复任务。用工单定位同一订单、账户版本或账本交易，核对主库快照、状态日志及所属事件。不要为消除告警直接改余额或分录。
3. `OUTBOX_LAG` 先确认 Kafka 可用、Dispatcher 健康、租约到期及最老积压；`OUTBOX_DEAD` 需复核原因。已确认须重放时，在隔离/维护窗口由运营按该事件唯一键保存并重新投递原信封、原分区键和原 `event_id`，使用既有 Kafka 发布设施，不为同一业务重造事件。对于仍显示 `dead` 的行，须按运维审批修复该条投递记录，否则告警保留。`INBOX_LAG` 检查实际 `group_id`、分区和消费者错误；以单事件重放为先，不跨过失败位点或批量重置消费组。
4. 资金或库存事实确实不一致时，保留异常、快照和独立审计。只按审批后的原业务命令或明确的前向补偿事务修复；没有匹配补偿时保留工单及冻结。对账从主库再次读到一致会关闭工单，后台自动按原结算业务键重试。消费者恢复后核对 Inbox、实际投影与本人通知补读。

## 覆盖边界

在线库存核对覆盖单笔预占状态、件数和共享库存下限；共享 SKU 全量可售来源与累计预占/已售对账须结合旧渠道历史调整和退款，避免在在线结算事务中聚合热点 SKU。轮扫会遍历现存索引主键范围；部署方按范围、数据量和实测写入预算验收完整轮扫时限。进程指标是采样，不替代数据库工单。

### 小型隔离库离线核对

停跑验收流量后，可用只读连接核对**一次性小型隔离库**。下列聚合遍历全样本，不能放在在线工作者或生产请求中。库存从所有渠道预占记录重算预占及已售，部分退款扣掉已回补件数；可售入库历史仍需使用同源入库和调整事实另行核对。`reserve_mismatch`、`sold_mismatch`、`balance_mismatch` 和 `net_minor` 均应为零。

```sql
START TRANSACTION WITH CONSISTENT SNAPSHOT, READ ONLY;
WITH sku AS (
    SELECT r.product_id,r.sku_code,SUM(IF(r.status=1,r.quantity,0)) AS held,
        SUM(IF(r.status=3,CAST(r.quantity AS DECIMAL(30,0))-COALESCE(s.refunded_quantity,0),0)) AS sold
    FROM commerce_inventory_reservation r
    LEFT JOIN commerce_sim_order s ON s.order_id=r.trade_order_id
    GROUP BY r.product_id,r.sku_code
)
SELECT COUNT(*) AS sku_rows,SUM(i.reserved<>COALESCE(sku.held,0)) AS reserve_mismatch,
    SUM(i.sold<>COALESCE(sku.sold,0)) AS sold_mismatch
FROM commerce_inventory i
LEFT JOIN sku ON sku.product_id=i.product_id AND sku.sku_code=i.sku_code;

WITH balances AS (
    SELECT account_id,COUNT(*) AS num,SUM(delta_minor) AS minor
    FROM commerce_sim_ledger_entry GROUP BY account_id
)
SELECT COUNT(*) AS accounts,SUM(a.balance_minor<>COALESCE(b.minor,0) OR a.version<>COALESCE(b.num,0)) AS balance_mismatch
FROM commerce_sim_account a LEFT JOIN balances b ON b.account_id=a.account_id;

SELECT COUNT(*) AS ledger_entries,COALESCE(SUM(delta_minor),0) AS net_minor FROM commerce_sim_ledger_entry;
COMMIT;
```
