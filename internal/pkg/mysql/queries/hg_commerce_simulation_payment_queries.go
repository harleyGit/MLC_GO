package SQLQueriesPackage

const (
	// 成功状态只在账本、预占和履约均已完成且数据库时钟未过期时推进。
	HGSimPaymentCommitSQL = `UPDATE payment_order SET payment_status=2,paid_at=UTC_TIMESTAMP(3)
		WHERE payment_id=? AND payment_status=1 AND payment_type='VIRTUAL_CARD' AND channel='MLC_VIRTUAL_BANK' AND expire_at>UTC_TIMESTAMP(3)`
	HGSimCommercePaidSQL      = `UPDATE commerce_order SET status=2 WHERE trade_order_id=? AND checkout_mode=2 AND status=1`
	HGSimFulfillmentInsertSQL = `INSERT INTO commerce_sim_fulfillment(order_id,merchant_id,state,ship_deadline)
		VALUES (?,?,'WAIT_PACK',UTC_TIMESTAMP(3)+INTERVAL 48 HOUR)`
	HGSimFulfillmentReadStateSQL = `SELECT state FROM commerce_sim_fulfillment WHERE order_id=?`
	// 付款和退款始终在账户前取得预占与 SKU 库存锁，避免不同订单互相等待。
	HGSimHeldAndInventoryLockSQL = `SELECT i.reserved FROM commerce_inventory_reservation r
		JOIN commerce_inventory i ON i.product_id=r.product_id AND i.sku_code=r.sku_code
		WHERE r.trade_order_id=? AND r.status=1 AND r.product_id=? AND r.sku_code=? AND r.quantity=? FOR UPDATE`
	// 依赖 (checkout_mode,status,expire_at,id) 索引，每批 20，关单事务再次锁定并核对。
	HGSimDueCheckoutSQL = `SELECT trade_order_id FROM commerce_order FORCE INDEX (idx_commerce_mode_expiry)
		WHERE checkout_mode=2 AND status=1 AND expire_at<=UTC_TIMESTAMP(3) ORDER BY expire_at,id LIMIT 20`
	HGSimFixtureExpirePaymentSQL = `UPDATE payment_order p JOIN commerce_sim_order s ON s.payment_id=p.payment_id
		JOIN commerce_order o ON o.trade_order_id=s.order_id AND o.checkout_mode=2
		SET p.expire_at=UTC_TIMESTAMP(3)-INTERVAL 1 SECOND,o.expire_at=UTC_TIMESTAMP(3)-INTERVAL 1 SECOND WHERE p.payment_id=?`
	HGSimFixtureOrderPaymentSumSQL = `SELECT COUNT(*),COALESCE(SUM(e.delta_minor),0)
		FROM commerce_sim_ledger_tx t JOIN commerce_sim_ledger_entry e ON e.ledger_tx_id=t.ledger_tx_id WHERE t.biz_type='PAYMENT' AND t.biz_id=?`
)
