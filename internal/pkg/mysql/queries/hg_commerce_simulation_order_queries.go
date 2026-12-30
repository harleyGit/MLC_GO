package SQLQueriesPackage

const (
	// 重用已审核实物商品、SKU、库存与即时价 JOIN；实时价格及内容版本用于报价重算。
	HGSimQuoteCatalogSQL = `SELECT p.merchant_id,v.title,s.sku_code,s.specs_json,COALESCE(o.price_cent,s.price_cent),
		COALESCE(i.available,0),p.published_version,COALESCE(o.version,0),UTC_TIMESTAMP(3)` + hgCommercePhysicalQuoteFrom
	HGSimQuoteInsertSQL = `INSERT INTO commerce_sim_quote(quote_id,buyer_id,product_id,sku_id,address_id,address_revision,
		quantity,product_version,price_version,amount_minor,expires_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`
	HGSimQuoteLockSQL = `SELECT product_id,sku_id,address_id,address_revision,quantity,product_version,price_version,amount_minor,expires_at
		FROM commerce_sim_quote WHERE quote_id=? AND buyer_id=? FOR UPDATE`
	HGSimQuoteConsumedSQL = `SELECT 1 FROM commerce_sim_order WHERE quote_id=?`
	// 地址业务 ID 唯一点查，追加精确 owner；锁定后的内容用于报价对比和加密快照。
	HGSimOrderAddressSQL     = `SELECT receiver_name,receiver_phone,region,detail_address FROM user_addresses WHERE address_id=? AND user_id=? AND BINARY user_id=?`
	HGSimOrderAddressLockSQL = HGSimOrderAddressSQL + ` FOR UPDATE`

	// 旧字段完整保留；仅模拟模式使用加密扩展，不将明文复制到旧订单表。
	HGSimSetModeSQL       = `UPDATE commerce_order SET checkout_mode=2 WHERE trade_order_id=? AND checkout_mode=0 AND status=1`
	HGSimOrderInsertSQL   = `INSERT INTO commerce_sim_order(order_id,quote_id,payment_id,address_box,state) VALUES(?,?,?,?,'PENDING_PAYMENT')`
	HGSimPaymentInsertSQL = `INSERT INTO payment_order(payment_id,trade_order_id,user_id,request_id,request_hash,payment_type,currency,amount,payment_status,channel,expire_at)
		VALUES(?,?,?,?,?,'VIRTUAL_CARD','CNY',?,1,'MLC_VIRTUAL_BANK',?)`
	// 全部既有新模式命令首先锁定同一 commerce_order 唯一行；after-sale、发货与支付共享顺序。
	HGSimOrderLockSQL = `SELECT user_id FROM commerce_order WHERE trade_order_id=? AND checkout_mode=2 FOR UPDATE`
	hgSimOrderColumns = `o.id,s.order_id,s.payment_id,o.user_id,o.merchant_id,o.product_id,o.sku_id,o.sku_code,o.title,
		o.specs_json,o.quantity,o.total_cent,s.state,p.payment_status,s.version,s.close_reason,o.created_at,o.expire_at,UTC_TIMESTAMP(3),
		COALESCE(f.state,''),COALESCE(f.active_shipment_id,''),COALESCE(f.refund_blocked,FALSE),COALESCE(z.status,'NOT_ELIGIBLE'),
		s.refunded_quantity,s.refunded_minor,s.after_sale_id,s.after_sale_status,o.address_id=''`
	hgSimOrderJoin = ` FROM commerce_order o JOIN commerce_sim_order s ON s.order_id=o.trade_order_id
		JOIN payment_order p ON p.payment_id=s.payment_id AND p.trade_order_id=o.trade_order_id AND BINARY p.user_id=BINARY o.user_id
		AND p.payment_type='VIRTUAL_CARD' AND p.channel='MLC_VIRTUAL_BANK' AND p.amount=o.total_cent AND p.currency='CNY'
		LEFT JOIN commerce_sim_fulfillment f ON f.order_id=s.order_id AND f.merchant_id=o.merchant_id
		LEFT JOIN commerce_sim_settlement z ON z.order_id=s.order_id AND z.merchant_id=o.merchant_id`
	HGSimOrderDetailSQL = `SELECT ` + hgSimOrderColumns + hgSimOrderJoin + `
		WHERE o.checkout_mode=2 AND o.trade_order_id=?`
	HGSimOwnerOrderSQL = HGSimOrderDetailSQL + ` AND o.user_id=? AND BINARY o.user_id=?`
	// 按 (user_id,checkout_mode,id) 索引取最多 51 笔游标候选后再点查；不返回地址、买家凭证。
	HGSimBuyerOrderPageSQL = `SELECT ` + hgSimOrderColumns + `
		FROM (SELECT id FROM commerce_order FORCE INDEX (idx_commerce_buyer_mode_cursor)
			WHERE user_id=? AND BINARY user_id=? AND checkout_mode=2 AND id<=? ORDER BY id DESC LIMIT 51) AS page
		STRAIGHT_JOIN commerce_order o ON o.id=page.id
		STRAIGHT_JOIN commerce_sim_order s ON s.order_id=o.trade_order_id
		STRAIGHT_JOIN payment_order p ON p.payment_id=s.payment_id AND p.trade_order_id=s.order_id AND BINARY p.user_id=BINARY o.user_id
			AND p.payment_type='VIRTUAL_CARD' AND p.channel='MLC_VIRTUAL_BANK' AND p.amount=o.total_cent AND p.currency='CNY'
		LEFT JOIN commerce_sim_fulfillment f ON f.order_id=s.order_id AND f.merchant_id=o.merchant_id
		LEFT JOIN commerce_sim_settlement z ON z.order_id=s.order_id AND z.merchant_id=o.merchant_id
		ORDER BY o.id DESC LIMIT 51`
	HGSimAddressBoxSQL = `SELECT s.address_box FROM commerce_sim_order s JOIN commerce_order o ON o.trade_order_id=s.order_id
		WHERE s.order_id=? AND o.checkout_mode=2 AND o.user_id=? AND BINARY o.user_id=?`
	HGSimOrderStateSQL   = `UPDATE commerce_sim_order SET state=?,version=version+1,close_reason=? WHERE order_id=? AND version=? AND state=?`
	HGSimClosePaymentSQL = `UPDATE payment_order SET payment_status=4 WHERE payment_id=? AND payment_type='VIRTUAL_CARD'
		AND channel='MLC_VIRTUAL_BANK' AND payment_status=1`
	HGSimFixtureChangeAddressSQL = `UPDATE user_addresses SET detail_address=? WHERE address_id=? AND user_id=?`
)
