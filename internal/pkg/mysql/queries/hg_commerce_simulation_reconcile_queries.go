package SQLQueriesPackage

const (
	// 单范围租约只保护一页游标。同一实例同时只处理一页，其他实例跳过持有范围的工作者。
	HGSimAuditCursorLockSQL = `SELECT after_key FROM commerce_sim_reconcile_cursor WHERE scope=? FOR UPDATE SKIP LOCKED`
	HGSimAuditCursorSaveSQL = `UPDATE commerce_sim_reconcile_cursor SET after_key=?,
		swept_at=IF(?='',UTC_TIMESTAMP(3),swept_at) WHERE scope=?`
	HGSimAuditCaseOpenSQL = `INSERT INTO commerce_sim_reconcile_case(scope,subject_id,reason_code,account_id,peer_account_id)
		VALUES(?,?,?,?,?) AS found ON DUPLICATE KEY UPDATE reason_code=found.reason_code,
		account_id=found.account_id,peer_account_id=found.peer_account_id,is_open=TRUE,last_seen_at=UTC_TIMESTAMP(3),resolved_at=NULL`
	HGSimAuditCaseResolveSQL = `UPDATE commerce_sim_reconcile_case SET is_open=FALSE,resolved_at=UTC_TIMESTAMP(3)
		WHERE scope=? AND subject_id=? AND is_open=TRUE`
	HGSimAuditOpenOrderSQL   = `SELECT EXISTS(SELECT 1 FROM commerce_sim_reconcile_case WHERE scope='ORDER' AND subject_id=? AND is_open=TRUE)`
	HGSimAuditOpenAccountSQL = `SELECT EXISTS(SELECT 1 FROM commerce_sim_reconcile_case WHERE account_id=? AND is_open=TRUE)
		OR EXISTS(SELECT 1 FROM commerce_sim_reconcile_case WHERE peer_account_id=? AND is_open=TRUE)`
	// 最大 51 行，按 scope 与 subject_id 复合游标取已打开工单，不携带客户信息。
	HGSimAuditCasesSQL = `SELECT scope,subject_id,reason_code,first_seen_at,last_seen_at FROM commerce_sim_reconcile_case FORCE INDEX (idx_commerce_sim_case_active)
		WHERE is_open=TRUE AND (scope>? OR (scope=? AND subject_id>?)) ORDER BY scope,subject_id LIMIT 51`
	// 管理抓取不访问数据库；工作者采样上限 1001，达到上限时只表示至少 1001。
	HGSimAuditOpenCountSQL = `SELECT COUNT(*) FROM (SELECT 1 FROM commerce_sim_reconcile_case FORCE INDEX (idx_commerce_sim_case_active)
		WHERE is_open=TRUE AND scope=? LIMIT 1001) AS bounded`

	HGSimAuditOrderIDsSQL = `SELECT order_id FROM commerce_sim_order WHERE order_id>? ORDER BY order_id LIMIT 24`
	// 单订单核对均走主/唯一键；成功售后按专用索引最多读取 11 笔（多一笔用于识别异常）。
	// 同一 SQL 快照识别原单、库存、担保、退款、结算、收货和运单差异，避免多个查询读到不同提交。
	HGSimAuditOrderSQL = `WITH sale AS (
		SELECT a.quantity,a.amount_minor,r.refund_order_id AS refund_found,
			CASE WHEN src.account_id IS NOT NULL AND dest.account_id IS NOT NULL AND debit.line_no IS NOT NULL AND credit.line_no IS NOT NULL
				THEN l.ledger_tx_id END AS ledger_found
		FROM commerce_sim_after_sale a FORCE INDEX (idx_commerce_sim_sale_order_result)
		JOIN commerce_sim_order original ON original.order_id=a.order_id
		LEFT JOIN refund_order r ON r.refund_order_id=a.refund_id AND r.trade_order_id=a.order_id
			AND BINARY r.user_id=a.buyer_id AND r.currency='CNY' AND r.refund_status=2 AND r.amount=a.amount_minor
			AND r.payment_order_id=original.payment_id
		LEFT JOIN commerce_sim_ledger_tx l ON l.ledger_tx_id=a.ledger_tx_id AND l.biz_type='REFUND'
			AND l.biz_id=BINARY r.refund_order_id AND l.amount_minor=a.amount_minor
		LEFT JOIN commerce_sim_account src ON src.account_id=l.debit_account_id AND src.account_kind='ESCROW' AND src.owner_key=BINARY a.order_id
		LEFT JOIN commerce_sim_account dest ON dest.account_id=l.credit_account_id AND dest.account_kind='BUYER' AND dest.owner_key=a.buyer_id
		LEFT JOIN commerce_sim_ledger_entry debit ON debit.ledger_tx_id=l.ledger_tx_id AND debit.line_no=1
			AND debit.account_id=l.debit_account_id AND debit.delta_minor=-l.amount_minor
		LEFT JOIN commerce_sim_ledger_entry credit ON credit.ledger_tx_id=l.ledger_tx_id AND credit.line_no=2
			AND credit.account_id=l.credit_account_id AND credit.delta_minor=l.amount_minor
		WHERE a.order_id=? AND a.status='REFUNDED' ORDER BY a.after_sale_id LIMIT 11
	), totals AS (
		SELECT COALESCE(SUM(quantity),0) AS qty,COALESCE(SUM(amount_minor),0) AS minor,
			COUNT(*) AS total,COUNT(refund_found) AS refunds,COUNT(ledger_found) AS entries FROM sale
	) SELECT CASE
		WHEN o.trade_order_id IS NULL OR t.trade_order_id IS NULL OR p.payment_id IS NULL OR
			CASE s.state WHEN 'PENDING_PAYMENT' THEN o.status<>1 OR t.trade_status<>1 OR p.payment_status<>1
			WHEN 'CLOSED' THEN o.status<>5 OR t.trade_status<>5 OR p.payment_status<>4
			WHEN 'PAID' THEN o.status<>2 OR t.trade_status<>2 OR p.payment_status<>2
			WHEN 'SHIPPING' THEN o.status<>3 OR t.trade_status<>3 OR p.payment_status<>2
			WHEN 'DELIVERED' THEN o.status<>3 OR t.trade_status<>3 OR p.payment_status<>2
			WHEN 'COMPLETED' THEN o.status<>4 OR t.trade_status<>4 OR p.payment_status<>2
			WHEN 'REFUNDED' THEN o.status<>6 OR t.trade_status<>7 OR p.payment_status<>2 ELSE TRUE END
			THEN 'ORDER_PAYMENT'
		WHEN r.reservation_id IS NULL OR i.product_id IS NULL OR r.quantity<>o.quantity OR
			r.status<>CASE s.state WHEN 'PENDING_PAYMENT' THEN 1 WHEN 'CLOSED' THEN 2
				ELSE IF(s.refunded_quantity=o.quantity,4,3) END OR
			(r.status=1 AND i.reserved<o.quantity) OR
			(r.status=3 AND CAST(i.sold AS DECIMAL(30,0))<CAST(o.quantity AS DECIMAL(30,0))-s.refunded_quantity)
			THEN 'INVENTORY_RESERVATION'
		WHEN totals.total>10 OR totals.total<>totals.refunds OR totals.total<>totals.entries
			OR totals.qty<>s.refunded_quantity OR totals.qty>o.quantity OR totals.minor<>s.refunded_minor
			OR totals.minor*o.quantity<>totals.qty*o.total_cent THEN 'REFUND_LEDGER'
		WHEN p.payment_status<>2 AND (pay.ledger_tx_id IS NOT NULL OR f.order_id IS NOT NULL OR z.order_id IS NOT NULL) THEN 'UNPAID_FUNDING'
		WHEN p.payment_status=2 AND (pay.ledger_tx_id IS NULL OR pay.amount_minor<>o.total_cent OR
			NOT EXISTS(SELECT 1 FROM commerce_sim_ledger_entry WHERE ledger_tx_id=pay.ledger_tx_id AND line_no=1
				AND account_id=pay.debit_account_id AND delta_minor=-p.amount) OR
			NOT EXISTS(SELECT 1 FROM commerce_sim_ledger_entry WHERE ledger_tx_id=pay.ledger_tx_id AND line_no=2
				AND account_id=pay.credit_account_id AND delta_minor=p.amount)) THEN 'PAYMENT_LEDGER'
		WHEN p.payment_status=2 AND (e.account_id IS NULL OR b.account_id IS NULL OR
			e.balance_minor<>o.total_cent-s.refunded_minor-IF(z.status='SETTLED',z.net_minor,0)) THEN 'ESCROW_BALANCE'
		WHEN t.order_type='MEMBERSHIP' AND (o.address_id<>'' OR o.quantity<>1 OR f.order_id IS NOT NULL OR z.order_id IS NOT NULL OR s.state NOT IN ('PENDING_PAYMENT','CLOSED','PAID','REFUNDED')) THEN 'VIRTUAL_FULFILLMENT'
		WHEN t.order_type<>'MEMBERSHIP' AND p.payment_status=2 AND (f.order_id IS NULL OR (f.active_shipment_id<>'' AND h.shipment_id IS NULL)
			OR (s.state='PAID' AND (f.state IN ('SHIPPING','DELIVERED') OR COALESCE(h.stage,0)>0))
			OR (s.state='SHIPPING' AND (f.state<>'SHIPPING' OR h.shipment_id IS NULL OR h.stage NOT BETWEEN 1 AND 3))
			OR (s.state IN ('DELIVERED','COMPLETED') AND (f.state<>'DELIVERED' OR h.shipment_id IS NULL OR h.stage<>4 OR f.delivered_at IS NULL
				OR NOT (f.delivered_at<=>h.last_occurred_at)
				OR NOT EXISTS(SELECT 1 FROM commerce_sim_tracking WHERE shipment_id=h.shipment_id AND stage=4
					AND occurred_at=f.delivered_at AND inactive=FALSE LIMIT 1)))
			OR (s.state='COMPLETED')<>(f.receipt_confirmed_at IS NOT NULL)) THEN 'SHIPMENT_DELIVERY'
		WHEN (s.state='COMPLETED')<>(z.order_id IS NOT NULL)
			OR (z.order_id IS NOT NULL AND (z.gross_minor<>o.total_cent OR z.refund_minor<>s.refunded_minor
				OR z.net_minor<>o.total_cent-s.refunded_minor OR
				(z.status='SETTLED' AND (zledger.ledger_tx_id IS NULL OR zledger.debit_account_id<>e.account_id
					OR shop.account_id IS NULL OR
					NOT EXISTS(SELECT 1 FROM commerce_sim_ledger_entry WHERE ledger_tx_id=zledger.ledger_tx_id AND line_no=1
						AND account_id=zledger.debit_account_id AND delta_minor=-z.net_minor) OR
					NOT EXISTS(SELECT 1 FROM commerce_sim_ledger_entry WHERE ledger_tx_id=zledger.ledger_tx_id AND line_no=2
						AND account_id=zledger.credit_account_id AND delta_minor=z.net_minor)))))
			THEN 'SETTLEMENT_LEDGER'
		WHEN audit.version IS NULL THEN 'ORDER_AUDIT'
		ELSE '' END
	FROM commerce_sim_order s CROSS JOIN totals
	LEFT JOIN commerce_order o ON o.trade_order_id=s.order_id AND o.checkout_mode=2
	LEFT JOIN trade_order t ON t.trade_order_id=o.trade_order_id AND BINARY t.user_id=BINARY o.user_id
		AND t.currency='CNY' AND t.payable_amount=o.total_cent
	LEFT JOIN payment_order p ON p.payment_id=s.payment_id AND p.trade_order_id=s.order_id AND BINARY p.user_id=BINARY o.user_id
		AND p.currency='CNY' AND p.amount=o.total_cent AND p.payment_type='VIRTUAL_CARD' AND p.channel='MLC_VIRTUAL_BANK'
	LEFT JOIN commerce_inventory_reservation r ON r.trade_order_id=s.order_id AND r.product_id=o.product_id AND r.sku_code=o.sku_code
	LEFT JOIN commerce_inventory i ON i.product_id=o.product_id AND i.sku_code=o.sku_code
	LEFT JOIN commerce_sim_ledger_tx pay ON pay.biz_type='PAYMENT' AND pay.biz_id=BINARY s.payment_id
	LEFT JOIN commerce_sim_account e ON e.account_id=pay.credit_account_id AND e.account_kind='ESCROW' AND e.owner_key=BINARY s.order_id
	LEFT JOIN commerce_sim_account b ON b.account_id=pay.debit_account_id AND b.account_kind='BUYER' AND b.owner_key=BINARY o.user_id
	LEFT JOIN commerce_sim_fulfillment f ON f.order_id=s.order_id AND f.merchant_id=o.merchant_id
	LEFT JOIN commerce_sim_shipment h ON h.shipment_id=f.active_shipment_id AND h.order_id=s.order_id AND h.pickup_status<>'CANCELLED'
	LEFT JOIN commerce_sim_settlement z ON z.order_id=s.order_id AND z.merchant_id=o.merchant_id
	LEFT JOIN commerce_sim_ledger_tx zledger ON zledger.ledger_tx_id=z.ledger_tx_id AND zledger.biz_type='SETTLEMENT'
		AND zledger.biz_id=BINARY z.settlement_id AND zledger.amount_minor=z.net_minor
	LEFT JOIN commerce_sim_account shop ON shop.account_id=zledger.credit_account_id AND shop.account_kind='SHOP'
		AND LEFT(shop.owner_key,OCTET_LENGTH(o.merchant_id)+1)=BINARY CONCAT(o.merchant_id,':')
	LEFT JOIN commerce_sim_state_log audit ON audit.order_id=s.order_id AND audit.version=s.version AND audit.to_state=s.state
	WHERE s.order_id=?`

	// 账户峰值余额与主键最新分录的版本和尾额应一致；0 版本只允许无分录、余额零。
	hgSimAuditAccountFacts = `LEFT JOIN commerce_sim_ledger_entry head ON head.account_id=a.account_id
		AND head.account_version=(SELECT e.account_version FROM commerce_sim_ledger_entry e WHERE e.account_id=a.account_id
			ORDER BY e.account_version DESC LIMIT 1)`
	hgSimAuditAccountBroken = `((a.version=0 AND (head.ledger_tx_id IS NOT NULL OR a.balance_minor<>0)) OR
		(a.version>0 AND (head.ledger_tx_id IS NULL OR head.account_version<>a.version OR head.balance_after_minor<>a.balance_minor)))`
	HGSimAuditAccountPointSQL = `SELECT ` + hgSimAuditAccountBroken + ` FROM commerce_sim_account a ` + hgSimAuditAccountFacts + ` WHERE a.account_id=?`
	HGSimAuditAccountPageSQL  = `SELECT a.account_id,IF(` + hgSimAuditAccountBroken + `,'ACCOUNT_BALANCE',''),a.account_id,''
		FROM commerce_sim_account a ` + hgSimAuditAccountFacts + ` WHERE a.account_id>? ORDER BY a.account_id LIMIT 64`

	// 每页走账本交易主键；每一条复式腿按账户+版本唯一键与上一个余额连接。
	// 等式使用 DECIMAL 规避损坏数据触发有符号 BIGINT 溢出；无前继仅允许第 1 版。
	HGSimAuditLedgerPageSQL = `SELECT t.ledger_tx_id,IF(d.line_no IS NULL OR c.line_no IS NULL OR
		d.account_id<>t.debit_account_id OR c.account_id<>t.credit_account_id OR d.delta_minor<>-t.amount_minor OR c.delta_minor<>t.amount_minor OR
		(d.account_version>1 AND pd.line_no IS NULL) OR (c.account_version>1 AND pc.line_no IS NULL) OR
		CAST(COALESCE(pd.balance_after_minor,0) AS DECIMAL(30,0))+d.delta_minor<>d.balance_after_minor OR
		CAST(COALESCE(pc.balance_after_minor,0) AS DECIMAL(30,0))+c.delta_minor<>c.balance_after_minor OR
		da.account_id IS NULL OR ca.account_id IS NULL,'LEDGER_ENTRY',''),t.debit_account_id,t.credit_account_id
		FROM commerce_sim_ledger_tx t
		LEFT JOIN commerce_sim_ledger_entry d ON d.ledger_tx_id=t.ledger_tx_id AND d.line_no=1
		LEFT JOIN commerce_sim_ledger_entry c ON c.ledger_tx_id=t.ledger_tx_id AND c.line_no=2
		LEFT JOIN commerce_sim_ledger_entry pd ON pd.account_id=d.account_id AND pd.account_version=d.account_version-1
		LEFT JOIN commerce_sim_ledger_entry pc ON pc.account_id=c.account_id AND pc.account_version=c.account_version-1
		LEFT JOIN commerce_sim_account da ON da.account_id=d.account_id
		LEFT JOIN commerce_sim_account ca ON ca.account_id=c.account_id
		WHERE t.ledger_tx_id>? ORDER BY t.ledger_tx_id LIMIT 64`

	// 先用自增主键取 64 行共享 Outbox，再判定本模块事件；不扫全局待办或载荷，不提前判断刚发布的消息。
	HGSimAuditEventPageSQL = `WITH page AS (SELECT id,event_id,event_name,status,created_at,published_at
		FROM outbox_event WHERE id>? ORDER BY id LIMIT 64)
		SELECT CAST(p.id AS CHAR),CASE
			WHEN p.event_name NOT IN ('mall.sim_trade.changed','mall.sim_bank.decided') THEN ''
			WHEN p.status='dead' THEN 'OUTBOX_DEAD'
			WHEN p.status='pending' AND p.created_at<UTC_TIMESTAMP(3)-INTERVAL 60 SECOND THEN 'OUTBOX_LAG'
			WHEN p.status='published' AND p.published_at<UTC_TIMESTAMP(3)-INTERVAL 60 SECOND AND i.event_id IS NULL
				AND (? OR prior_case.reason_code='INBOX_LAG' AND prior_case.is_open=TRUE) THEN 'INBOX_LAG'
			ELSE '' END,'',''
		FROM page p LEFT JOIN commerce_sim_inbox i ON i.consumer='commerce_simulation' AND i.event_id=CONVERT(p.event_id USING ascii) COLLATE ascii_bin
		LEFT JOIN commerce_sim_reconcile_case prior_case ON prior_case.scope='EVENT'
			AND prior_case.subject_id=CAST(p.id AS CHAR CHARACTER SET ascii) COLLATE ascii_bin
		ORDER BY p.id`

	// 下列定向查询仅用于一次性隔离 MySQL 的故障注入，按随机测试订单及业务 ID 写入并原样复原。
	HGSimFixtureAuditEscrowDeltaSQL = `UPDATE commerce_sim_account SET balance_minor=balance_minor+?
		WHERE owner_key=? AND account_kind='ESCROW'`
	HGSimFixtureAuditOpenCaseSQL        = `SELECT reason_code,is_open FROM commerce_sim_reconcile_case WHERE scope=? AND subject_id=?`
	HGSimFixtureAuditOutboxFindSQL      = `SELECT id,event_id FROM outbox_event WHERE event_key=? AND event_name='mall.sim_trade.changed' ORDER BY id DESC LIMIT 1`
	HGSimFixtureAuditOutboxPublishedSQL = `UPDATE outbox_event SET status='published',published_at=UTC_TIMESTAMP(3)-INTERVAL 2 MINUTE
		WHERE id=? AND event_id=? AND event_key=?`
	// 只读独占性能夹具应用账号可见的计数；实例死锁计数由隔离监控账号另行采样。
	HGSimFixtureCapacityCountersSQL = `SHOW GLOBAL STATUS WHERE Variable_name IN ('Com_commit','Innodb_row_lock_waits')`
	HGSimFixtureBuyerPagePlanSQL    = `EXPLAIN ANALYZE ` + HGSimBuyerOrderPageSQL
	HGSimFixtureShopPagePlanSQL     = `EXPLAIN ANALYZE ` + HGSimMerchantOrdersSQL
)
