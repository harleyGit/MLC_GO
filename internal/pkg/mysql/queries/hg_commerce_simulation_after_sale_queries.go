package SQLQueriesPackage

const (
	HGSimSaleCreateSQL = `INSERT INTO commerce_sim_after_sale(after_sale_id,order_id,buyer_id,merchant_id,quantity,
		amount_minor,reason,requires_return,status,exception_code) VALUES (?,?,?,?,?,?,?,?,?,?)`
	hgSimSaleColumns = `after_sale_id,order_id,merchant_id,quantity,amount_minor,reason,requires_return,status,version,
		proof_ref,review_note,exception_code,COALESCE(refund_id,''),created_at,updated_at`
	HGSimSaleReadSQL  = `SELECT ` + hgSimSaleColumns + ` FROM commerce_sim_after_sale WHERE after_sale_id=?`
	HGSimBuyerSaleSQL = HGSimSaleReadSQL + ` AND buyer_id=?`
	HGSimShopSaleSQL  = HGSimSaleReadSQL + ` AND merchant_id=?`
	// 已授权店铺范围内按业务 ID 续读，每页最多 51 项。
	HGSimShopSalesSQL = `SELECT ` + hgSimSaleColumns + ` FROM commerce_sim_after_sale FORCE INDEX (idx_commerce_sim_after_sale_shop)
		WHERE merchant_id=? AND after_sale_id<? ORDER BY after_sale_id DESC LIMIT 51`
	// 这些写入均持有 commerce_order 行锁及已验证售后版本；历史售后不能修改当前订单。
	HGSimSaleReviewSQL = `UPDATE commerce_sim_after_sale SET status=?,proof_ref=?,review_note=?,version=version+1,next_attempt_at=?
		WHERE after_sale_id=? AND version=? AND status=?`
	HGSimSaleManualSQL = `UPDATE commerce_sim_after_sale SET status='MANUAL_REVIEW',exception_code=?,version=version+1,next_attempt_at=NULL
		WHERE after_sale_id=? AND version=? AND status='REFUND_PENDING'`
	HGSimSaleOrderLinkSQL = `UPDATE commerce_sim_order SET after_sale_id=?,after_sale_status=? WHERE order_id=? AND version=?`
	HGSimSaleHoldSQL      = `UPDATE commerce_sim_fulfillment SET refund_blocked=TRUE WHERE order_id=? AND refund_blocked=FALSE`
	HGSimSaleReleaseSQL   = `UPDATE commerce_sim_fulfillment SET refund_blocked=FALSE,
		receipt_retry_at=CASE WHEN state='DELIVERED' AND receipt_confirmed_at IS NULL THEN ? ELSE receipt_retry_at END
		WHERE order_id=? AND refund_blocked=TRUE`
	HGSimRefundReservationLockSQL = `SELECT status,quantity FROM commerce_inventory_reservation
		WHERE trade_order_id=? AND product_id=? AND sku_code=? FOR UPDATE`
	HGSimRefundOrderTotalsSQL = `UPDATE commerce_sim_order SET refunded_quantity=refunded_quantity+?,refunded_minor=refunded_minor+?,
		after_sale_status='REFUNDED' WHERE order_id=? AND after_sale_id=? AND version=?`
	HGSimRefundDoneSQL = `UPDATE commerce_sim_after_sale SET refund_id=?,ledger_tx_id=?,status='REFUNDED',version=version+1,next_attempt_at=NULL
		WHERE after_sale_id=? AND version=? AND status='REFUND_PENDING'`
	HGSimCommerceRefundedSQL    = `UPDATE commerce_order SET status=6 WHERE trade_order_id=? AND checkout_mode=2 AND status IN (2,3)`
	HGSimTradeRefundedSQL       = `UPDATE trade_order SET trade_status=7 WHERE trade_order_id=? AND currency='CNY' AND trade_status IN (2,3)`
	HGSimSettlementNetRefundSQL = `UPDATE commerce_sim_settlement SET refund_minor=?,net_minor=?,status=?,next_attempt_at=GREATEST(due_at,UTC_TIMESTAMP(3))
		WHERE order_id=? AND status='ELIGIBLE' AND gross_minor=? AND refund_minor=?`
	// 退款后台按状态、到期及售后主键取 12 项；只退权威担保账户且不透支。
	HGSimDueRefundsSQL = `SELECT after_sale_id FROM commerce_sim_after_sale FORCE INDEX (idx_commerce_sim_after_sale_due)
		WHERE status='REFUND_PENDING' AND next_attempt_at<=UTC_TIMESTAMP(3) ORDER BY next_attempt_at,after_sale_id LIMIT 12`
	HGSimRefundDeferSQL = `UPDATE commerce_sim_after_sale SET next_attempt_at=UTC_TIMESTAMP(3)+INTERVAL 30 SECOND
		WHERE after_sale_id=? AND status='REFUND_PENDING' AND next_attempt_at<=UTC_TIMESTAMP(3)`
	HGSimFixtureRefundLedgerSQL = `SELECT r.refund_status,r.amount,t.amount_minor,COUNT(e.line_no),COALESCE(SUM(e.delta_minor),0)
		FROM refund_order r JOIN commerce_sim_ledger_tx t ON t.biz_type='REFUND' AND t.biz_id=r.refund_order_id
		JOIN commerce_sim_ledger_entry e ON e.ledger_tx_id=t.ledger_tx_id
		WHERE r.refund_order_id=? GROUP BY r.refund_status,r.amount,t.amount_minor`
)
