package SQLQueriesPackage

// HGMembershipFixtureSKUPriceSQL 仅更新隔离测试商品的报价价格，price_cent 单位为人民币分。
const HGMembershipFixtureSKUPriceSQL = `UPDATE commerce_sku SET price_cent=? WHERE sku_id=?`

// HGMembershipFixtureOrderOutboxSQL 只用于已确认隔离 MySQL 的主题及订单键核对，event_id 为外部不可伪造的唯一键。
const HGMembershipFixtureOrderOutboxSQL = `SELECT event_id,payload FROM outbox_event WHERE topic=? AND event_key=? AND event_name=? ORDER BY id`
