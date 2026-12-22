package SQLQueriesPackage

const (
	HGSimReceiptScheduleSQL  = `UPDATE commerce_sim_fulfillment SET auto_confirm_at=? WHERE order_id=? AND state='DELIVERED'`
	HGSimReceiptConfirmedSQL = `UPDATE commerce_sim_fulfillment SET receipt_confirmed_at=?,receipt_retry_at=NULL
		WHERE order_id=? AND state='DELIVERED' AND refund_blocked=FALSE AND receipt_confirmed_at IS NULL`
	HGSimCommerceCompletedSQL = `UPDATE commerce_order SET status=4 WHERE trade_order_id=? AND checkout_mode=2 AND status=3`
	HGSimTradeCompletedSQL    = `UPDATE trade_order SET trade_status=4,completed_at=?
		WHERE trade_order_id=? AND trade_status=3 AND currency='CNY'`
	HGSimSettlementCreateSQL = `INSERT INTO commerce_sim_settlement(settlement_id,order_id,merchant_id,gross_minor,refund_minor,net_minor,due_at,next_attempt_at)
		VALUES (?,?,?,?,?,?,?,?)`
	// 原付款账本业务键与担保/买家账户做 PK 点查，持有订单锁下验证精确余额。
	HGSimPaymentLedgerAccountsSQL = `SELECT e.account_id,e.balance_minor,b.account_id FROM commerce_sim_ledger_tx t
		JOIN commerce_sim_account e ON e.account_id=t.credit_account_id AND e.account_kind='ESCROW' AND e.owner_key=?
		JOIN commerce_sim_account b ON b.account_id=t.debit_account_id AND b.account_kind='BUYER' AND b.owner_key=?
		WHERE t.biz_type='PAYMENT' AND t.biz_id=? AND t.amount_minor=?`
	HGSimSettlementCommitSQL = `UPDATE commerce_sim_settlement SET status='SETTLED',ledger_tx_id=?,settled_at=UTC_TIMESTAMP(3)
		WHERE settlement_id=? AND status='ELIGIBLE' AND net_minor=?`
	hgSimSettlementColumns = `settlement_id,order_id,merchant_id,gross_minor,refund_minor,net_minor,status,due_at,settled_at`
	HGSimSettlementReadSQL = `SELECT ` + hgSimSettlementColumns + ` FROM commerce_sim_settlement WHERE order_id=?`
	// 商家只以本店已入账或待入账流水按店铺+业务 ID 索引续读，最多 51 条。
	HGSimMerchantSettlementsSQL = `SELECT ` + hgSimSettlementColumns + ` FROM commerce_sim_settlement FORCE INDEX (idx_commerce_sim_settlement_shop)
		WHERE merchant_id=? AND settlement_id<? ORDER BY settlement_id DESC LIMIT 51`
	// 自动确认和结算分开扫描，每批 12 行；命令在订单行锁内重验到期、售后、签收和账本。
	HGSimDueReceiptsSQL = `SELECT order_id FROM commerce_sim_fulfillment FORCE INDEX (idx_commerce_sim_receipt_due)
		WHERE receipt_due_at IS NOT NULL AND receipt_due_at<=UTC_TIMESTAMP(3) ORDER BY receipt_due_at,order_id LIMIT 12`
	HGSimDueSettlementsSQL = `SELECT order_id FROM commerce_sim_settlement FORCE INDEX (idx_commerce_sim_settlement_due)
		WHERE status='ELIGIBLE' AND next_attempt_at<=UTC_TIMESTAMP(3) ORDER BY next_attempt_at,order_id LIMIT 12`
	HGSimReceiptDeferSQL = `UPDATE commerce_sim_fulfillment SET receipt_retry_at=UTC_TIMESTAMP(3)+INTERVAL 30 SECOND
		WHERE order_id=? AND receipt_due_at<=UTC_TIMESTAMP(3)`
	HGSimSettlementDeferSQL = `UPDATE commerce_sim_settlement SET next_attempt_at=UTC_TIMESTAMP(3)+INTERVAL 30 SECOND
		WHERE order_id=? AND status='ELIGIBLE' AND next_attempt_at<=UTC_TIMESTAMP(3)`
	HGSimFixtureHoldFulfillmentSQL = `UPDATE commerce_sim_fulfillment SET refund_blocked=? WHERE order_id=?`
	HGSimFixtureSettlementDueSQL   = `UPDATE commerce_sim_settlement SET due_at=UTC_TIMESTAMP(3)-INTERVAL 1 SECOND,
		next_attempt_at=UTC_TIMESTAMP(3)-INTERVAL 1 SECOND WHERE order_id=? AND status='ELIGIBLE'`
	HGSimFixtureSettlementLedgerSQL = `SELECT e.balance_minor,m.balance_minor,t.amount_minor,
		(SELECT COUNT(*) FROM commerce_sim_ledger_entry WHERE ledger_tx_id=t.ledger_tx_id),
		(SELECT SUM(delta_minor) FROM commerce_sim_ledger_entry WHERE ledger_tx_id=t.ledger_tx_id)
		FROM commerce_sim_ledger_tx t
		JOIN commerce_sim_account e ON e.account_id=t.debit_account_id
		JOIN commerce_sim_account m ON m.account_id=t.credit_account_id
		WHERE t.biz_type='SETTLEMENT' AND t.biz_id=? AND e.account_kind='ESCROW' AND m.account_kind='SHOP'`
)
