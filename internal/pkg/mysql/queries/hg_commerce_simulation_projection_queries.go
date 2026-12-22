package SQLQueriesPackage

const (
	// 投影和通知均从主库读取当前事实；事件里的版本不能覆盖付款或配送状态。
	HGSimProjectionSourceSQL = `SELECT o.user_id,o.merchant_id,s.version,s.state,
		COALESCE(CASE WHEN p.payment_status=2 THEN m.user_id END,'')
		FROM commerce_sim_order s JOIN commerce_order o ON o.trade_order_id=s.order_id AND o.checkout_mode=2
		JOIN payment_order p ON p.payment_id=s.payment_id AND p.trade_order_id=s.order_id AND BINARY p.user_id=BINARY o.user_id
			AND p.payment_type='VIRTUAL_CARD' AND p.channel='MLC_VIRTUAL_BANK' AND p.amount=o.total_cent AND p.currency='CNY'
		LEFT JOIN mall_merchant m ON m.merchant_id=o.merchant_id AND m.status=1
		WHERE s.order_id=?`
	// 投影按订单 PK 只推进更大版本，和消费 Inbox 共用事务。
	HGSimProjectionUpsertSQL = `INSERT INTO commerce_sim_projection(order_id,order_version,state) VALUES (?,?,?) AS incoming
		ON DUPLICATE KEY UPDATE state=IF(incoming.order_version>commerce_sim_projection.order_version,incoming.state,commerce_sim_projection.state),
		order_version=GREATEST(commerce_sim_projection.order_version,incoming.order_version)`
	HGSimProjectionInboxReadSQL  = `SELECT 1 FROM commerce_sim_inbox WHERE consumer=? AND event_id=?`
	HGSimFixtureProjectionSQL    = `SELECT order_version,state FROM commerce_sim_projection WHERE order_id=?`
	HGSimFixtureOrderPayloadsSQL = `SELECT payload FROM outbox_event WHERE event_key=? AND event_name='mall.sim_trade.changed' ORDER BY id LIMIT 3`
)
