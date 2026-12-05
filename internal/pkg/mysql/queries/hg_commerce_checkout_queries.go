package SQLQueriesPackage

const (
	// 正式拼单只点查团主键，公开列表走 (product_id,sku_id,status,expire_at,group_id)，最多展示 20 个团。
	hgCommerceGroupColumns = `group_id,product_id,sku_id,unit_cent,target_members,held_members,paid_members,status,expire_at`
	HGCommerceGroupGetSQL  = `SELECT ` + hgCommerceGroupColumns + ` FROM commerce_group WHERE group_id=?`
	HGCommerceGroupLockSQL = HGCommerceGroupGetSQL + ` FOR UPDATE`
	HGCommerceGroupsSQL    = `SELECT g.group_id,g.product_id,g.sku_id,g.unit_cent,g.target_members,g.held_members,g.paid_members,g.status,g.expire_at
		FROM commerce_group g JOIN commerce_product p ON p.product_id=g.product_id AND p.sale_status='ON_SHELF'
		JOIN commerce_category c ON c.id=p.category_id AND c.status=1 AND c.regulated=0
		JOIN mall_merchant m ON m.merchant_id=p.merchant_id AND m.status=1
		JOIN commerce_sku s ON s.product_id=p.product_id AND s.content_version=p.published_version AND s.sku_id=g.sku_id
		LEFT JOIN commerce_sku_offer o ON o.product_id=s.product_id AND o.sku_code=s.sku_code
		WHERE g.product_id=? AND g.sku_id=? AND g.status=1 AND g.expire_at>UTC_TIMESTAMP(3)
		AND g.paid_members>0 AND g.held_members<g.target_members AND COALESCE(o.disabled,0)=0 ORDER BY g.expire_at,g.group_id LIMIT 20`
	HGCommerceGroupCreateSQL = `INSERT INTO commerce_group(group_id,product_id,sku_id,unit_cent,target_members,expire_at) VALUES(?,?,?,?,?,?)`
	// 团锁内限制累计入团记录（含已取消）；只探测第 50 条，避免刷取消放大成团批处理范围。
	HGCommerceGroupEnrollmentLimitSQL = `SELECT EXISTS(SELECT order_id FROM commerce_checkout WHERE group_id=? LIMIT 1 OFFSET 49)`
	HGCommerceGroupHoldSQL            = `UPDATE commerce_group SET held_members=held_members+1 WHERE group_id=? AND status=1 AND held_members<target_members`
	HGCommerceGroupUnholdSQL          = `UPDATE commerce_group SET held_members=held_members-1 WHERE group_id=? AND status=1 AND held_members>paid_members`
	HGCommerceGroupPaidSQL            = `UPDATE commerce_group SET paid_members=paid_members+1,status=? WHERE group_id=? AND status=1 AND paid_members<held_members`
	HGCommerceGroupFailSQL            = `UPDATE commerce_group SET status=3 WHERE group_id=? AND status=1 AND expire_at<=UTC_TIMESTAMP(3)`
	// 当前已发布 SKU 的拼单价，沿用单买报价的店铺、类目、版本与停售条件。
	HGCommerceGroupQuoteSQL = `SELECT p.merchant_id,v.title,s.sku_code,s.specs_json,IF(o.version IS NULL,s.group_price_cent,o.group_price_cent),COALESCE(i.available,0)
		FROM commerce_product p JOIN mall_merchant m ON m.merchant_id=p.merchant_id AND m.status=1
		JOIN commerce_category c ON c.id=p.category_id AND c.status=1 AND c.regulated=0
		JOIN commerce_product_version v ON v.product_id=p.product_id AND v.content_version=p.published_version AND v.product_type='PHYSICAL'
		JOIN commerce_sku s ON s.product_id=p.product_id AND s.content_version=p.published_version AND s.sku_id=?
		LEFT JOIN commerce_inventory i ON i.product_id=p.product_id AND i.sku_code=s.sku_code
		LEFT JOIN commerce_sku_offer o ON o.product_id=p.product_id AND o.sku_code=s.sku_code
		WHERE p.product_id=? AND p.sale_status='ON_SHELF' AND COALESCE(o.disabled,0)=0
		AND IF(o.version IS NULL,s.group_price_cent,o.group_price_cent)>0`
	// 买家锁下只探测第 11 条待处理结算，避免积压放大钱包与库存占用。
	HGCommerceCheckoutLimitSQL  = `SELECT EXISTS(SELECT order_id FROM commerce_checkout WHERE user_id=? AND next_check_at IS NOT NULL LIMIT 1 OFFSET 9)`
	HGCommerceCheckoutModeSQL   = `UPDATE commerce_order SET checkout_mode=1 WHERE trade_order_id=? AND checkout_mode=0`
	HGCommerceCheckoutInsertSQL = `INSERT INTO commerce_checkout(order_id,user_id,payment_id,group_id,coin_count,coin_discount_cent,coin_debit_id,next_check_at)
		VALUES(?,?,?,NULLIF(?,''),?,?,NULLIF(?,0),?)`
	HGCommerceCheckoutPaymentSQL = `INSERT INTO payment_order(payment_id,trade_order_id,user_id,request_id,request_hash,payment_type,currency,amount,payment_status,merchant_id,channel,expire_at)
		VALUES(?,?,?,?,?,'HOSTED','CNY',?,1,?,?,?)`
	// 付款、关闭、退款统一由排序靠前的拼单主键（若有）和订单唯一键串行化，跨调用锁序不变。
	HGCommerceCheckoutGetSQL = `SELECT o.trade_order_id,o.user_id,o.product_id,o.sku_code,o.quantity,o.status,o.expire_at,o.total_cent,
		f.payment_id,COALESCE(f.group_id,''),f.coin_count,COALESCE(f.coin_debit_id,0),f.started,f.close_requested,COALESCE(f.refund_id,''),
		p.payment_status,p.channel,p.merchant_id,COALESCE(p.external_payment_id,'')
		FROM commerce_checkout f JOIN commerce_order o ON o.trade_order_id=f.order_id AND o.checkout_mode=1
		JOIN payment_order p ON p.payment_id=f.payment_id AND p.trade_order_id=o.trade_order_id AND BINARY p.user_id=BINARY o.user_id AND p.amount=o.total_cent
			AND p.currency='CNY' AND p.payment_type='HOSTED' WHERE f.order_id=?`
	HGCommerceCheckoutLockSQL            = HGCommerceCheckoutGetSQL + ` FOR UPDATE`
	HGCommerceCheckoutStartSQL           = `UPDATE commerce_checkout SET started=1 WHERE order_id=? AND started=0 AND close_requested=0`
	HGCommerceCheckoutCloseSQL           = `UPDATE commerce_checkout SET close_requested=1,next_check_at=UTC_TIMESTAMP(3) WHERE order_id=? AND close_requested=0`
	HGCommerceCheckoutCheckSQL           = `UPDATE commerce_checkout SET next_check_at=? WHERE order_id=?`
	HGCommerceCheckoutDueSQL             = `SELECT order_id FROM commerce_checkout WHERE next_check_at<=UTC_TIMESTAMP(3) ORDER BY next_check_at,order_id LIMIT 20`
	HGCommerceCheckoutClaimSQL           = `UPDATE commerce_checkout SET next_check_at=UTC_TIMESTAMP(3)+INTERVAL 30 SECOND WHERE order_id=? AND next_check_at<=UTC_TIMESTAMP(3)`
	HGCommerceCheckoutStateSQL           = `UPDATE commerce_order SET status=? WHERE trade_order_id=? AND status=? AND checkout_mode=1`
	HGCommerceCheckoutPaidSQL            = `UPDATE payment_order SET payment_status=2,external_payment_id=?,paid_at=? WHERE payment_id=? AND currency='CNY' AND payment_type='HOSTED' AND payment_status=1`
	HGCommerceCheckoutClosedSQL          = `UPDATE payment_order SET payment_status=4 WHERE payment_id=? AND currency='CNY' AND payment_type='HOSTED' AND payment_status=1`
	HGCommerceCheckoutTradePaidSQL       = `UPDATE trade_order SET trade_status=2,paid_at=? WHERE trade_order_id=? AND currency='CNY' AND trade_status=1`
	HGCommerceCheckoutReservationSellSQL = `UPDATE commerce_inventory_reservation SET status=3 WHERE trade_order_id=? AND status=1`
	HGCommerceCheckoutStockSellSQL       = `UPDATE commerce_inventory SET reserved=reserved-?,sold=sold+?,version=version+1 WHERE product_id=? AND sku_code=? AND reserved>=?`
	// 同团累计最多扫描 50 条名额记录，按目标人数更新预占及单 SKU 库存，不按大表筛选。
	HGCommerceGroupSellSQL = `UPDATE commerce_checkout f JOIN commerce_inventory_reservation i ON i.trade_order_id=f.order_id
		JOIN commerce_order o ON o.trade_order_id=f.order_id SET i.status=3 WHERE f.group_id=? AND o.status=7 AND i.status=1`
	HGCommerceGroupFulfillSQL = `UPDATE commerce_checkout f JOIN commerce_order o ON o.trade_order_id=f.order_id
		SET o.status=2 WHERE f.group_id=? AND o.status=7`
	HGCommerceGroupDoneChecksSQL            = `UPDATE commerce_checkout SET next_check_at=NULL WHERE group_id=? AND next_check_at IS NOT NULL`
	HGCommerceCheckoutRestockReservationSQL = `UPDATE commerce_inventory_reservation SET status=4 WHERE trade_order_id=? AND status=3`
	HGCommerceCheckoutRestockSQL            = `UPDATE commerce_inventory SET sold=sold-?,available=available+?,version=version+1 WHERE product_id=? AND sku_code=? AND sold>=?`
	HGCommerceCheckoutRefundSQL             = `INSERT INTO refund_order(refund_order_id,trade_order_id,payment_order_id,user_id,request_id,request_hash,currency,amount,refund_status,reason)
		VALUES(?,?,?,?,?,?,'CNY',?,0,?)`
	HGCommerceCheckoutMarkRefundSQL  = `UPDATE commerce_checkout SET refund_id=?,next_check_at=UTC_TIMESTAMP(3) WHERE order_id=? AND refund_id IS NULL`
	HGCommerceCheckoutRefundProofSQL = `UPDATE refund_order SET refund_status=2,completed_at=UTC_TIMESTAMP(3) WHERE refund_order_id=? AND payment_order_id=? AND currency='CNY' AND amount=? AND refund_status IN (0,1)`
	HGCommerceCheckoutRefundRefSQL   = `UPDATE commerce_checkout SET refund_reference=?,next_check_at=NULL WHERE order_id=? AND refund_reference IS NULL`
	HGCommerceCheckoutTradeRefundSQL = `UPDATE trade_order SET trade_status=?,paid_at=COALESCE(paid_at,UTC_TIMESTAMP(3)) WHERE trade_order_id=? AND currency='CNY' AND trade_status=?`
)
