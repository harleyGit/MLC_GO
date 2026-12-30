package SQLQueriesPackage

const (
	// 活动店铺按业务 ID 点查，使用数据库的店主 ID 验证当前主体。
	HGSimShopOwnerSQL = `SELECT user_id FROM mall_merchant WHERE merchant_id=? AND status=1`
	// 商家详情的权限进入 SQL，且只返回已付模拟订单。收件地址另外限时、审计解封。
	HGSimMerchantOrderSQL     = HGSimOrderDetailSQL + ` AND o.merchant_id=? AND p.payment_status=2`
	HGSimMerchantOrderLockSQL = `SELECT trade_order_id FROM commerce_order WHERE trade_order_id=? AND checkout_mode=2 AND merchant_id=? FOR UPDATE`
	// 先按 (merchant_id,order_id) 定位已付款履约行，再点查订单、支付和扩展，扫描最多 51 个订单。
	HGSimMerchantOrderIDsSQL = `SELECT order_id FROM commerce_sim_fulfillment FORCE INDEX (idx_commerce_sim_active_shop)
		WHERE merchant_id=? AND order_id<? ORDER BY order_id DESC LIMIT 51`
	// 固定由已限页的 CTE 驱动，避免优化器先扫描店铺的全部履约行。
	hgSimMerchantPageJoin = ` FROM page
		STRAIGHT_JOIN commerce_order o ON o.trade_order_id=page.order_id AND o.merchant_id=? AND o.checkout_mode=2
		STRAIGHT_JOIN commerce_sim_order s ON s.order_id=page.order_id
		STRAIGHT_JOIN payment_order p ON p.payment_id=s.payment_id AND p.trade_order_id=s.order_id AND BINARY p.user_id=BINARY o.user_id
			AND p.payment_type='VIRTUAL_CARD' AND p.channel='MLC_VIRTUAL_BANK' AND p.amount=o.total_cent AND p.currency='CNY' AND p.payment_status=2
		STRAIGHT_JOIN commerce_sim_fulfillment f ON f.order_id=s.order_id AND f.merchant_id=o.merchant_id
		LEFT JOIN commerce_sim_settlement z ON z.order_id=s.order_id AND z.merchant_id=o.merchant_id
		ORDER BY page.order_id DESC`
	HGSimMerchantOrdersSQL = `WITH page AS (` + HGSimMerchantOrderIDsSQL + `) SELECT ` + hgSimOrderColumns + hgSimMerchantPageJoin
	HGSimFulfillmentSQL    = `SELECT state,active_shipment_id,refund_blocked,ship_deadline,delivered_at,receipt_due_at FROM commerce_sim_fulfillment WHERE order_id=? AND merchant_id=?`
	// 船运、退款和确认收货先锁定 commerce_order；履约行和运单只能随后读写。
	HGSimFulfillmentUpdateSQL = `UPDATE commerce_sim_fulfillment SET state=?,active_shipment_id=?,delivered_at=?
		WHERE order_id=? AND state=? AND active_shipment_id=?`
	HGSimAdvanceOrderVersionSQL  = `UPDATE commerce_sim_order SET version=version+1 WHERE order_id=? AND version=?`
	HGSimMerchantAddressAuditSQL = `INSERT INTO commerce_sim_receiver_access(order_id,merchant_id,actor_id) VALUES (?,?,?)`
	// 模拟预约按地址唯一索引点查并校验店主及默认状态，只持久化地址业务 ID。
	HGSimDefaultPickupAddressSQL = `SELECT address_id FROM user_addresses WHERE address_id=? AND user_id=? AND BINARY user_id=? AND is_default=1`
	HGSimPickupPointSQL          = `SELECT point_label FROM commerce_sim_pickup_point WHERE merchant_id=?`
	HGSimSavePickupPointSQL      = `INSERT INTO commerce_sim_pickup_point(merchant_id,point_label) VALUES (?,?) AS incoming
		ON DUPLICATE KEY UPDATE point_label=incoming.point_label`
	HGSimShipmentInsertSQL = `INSERT INTO commerce_sim_shipment(shipment_id,order_id,carrier_code,waybill_no,pickup_point,
		window_start,window_end,pickup_status,pickup_retry_at) VALUES (?,?,?,?,?,?,?,?,?)`
	HGSimShipmentReadSQL = `SELECT order_id,carrier_code,COALESCE(waybill_no,''),pickup_point,window_start,window_end,
		pickup_status,pickup_lease,failure_code,stage,accepted_at,last_occurred_at,created_at
		FROM commerce_sim_shipment WHERE shipment_id=?`
	HGSimShipmentCancelSQL = `UPDATE commerce_sim_shipment SET pickup_status='CANCELLED',pickup_retry_at=NULL
		WHERE shipment_id=? AND order_id=? AND stage=0 AND pickup_status<>'CANCELLED'`
	// 预约任务按状态与到期时间走联合索引；认领代次仅锁包裹行，提交后才调用适配器。
	HGSimDuePickupSQL = `SELECT shipment_id FROM commerce_sim_shipment FORCE INDEX (idx_commerce_sim_pickup_due)
		WHERE pickup_status='REQUESTED' AND pickup_retry_at<=UTC_TIMESTAMP(3) ORDER BY pickup_retry_at,shipment_id LIMIT 12`
	HGSimPickupClaimSQL = `UPDATE commerce_sim_shipment SET pickup_retry_at=UTC_TIMESTAMP(3)+INTERVAL 20 SECOND,pickup_lease=pickup_lease+1
		WHERE shipment_id=? AND pickup_status='REQUESTED' AND pickup_retry_at<=UTC_TIMESTAMP(3) AND pickup_lease=?`
	HGSimPickupResultSQL = `UPDATE commerce_sim_shipment SET pickup_status=?,waybill_no=?,pickup_retry_at=NULL,failure_code=?
		WHERE shipment_id=? AND pickup_status='REQUESTED' AND pickup_lease=? AND pickup_retry_at>UTC_TIMESTAMP(3) AND stage=0`
	HGSimTrackingDigestSQL = `SELECT request_hash FROM commerce_sim_tracking WHERE shipment_id=? AND event_id=?`
	HGSimTrackingInsertSQL = `INSERT INTO commerce_sim_tracking(shipment_id,event_id,stage,occurred_at,actor_id,request_hash,inactive)
		VALUES (?,?,?,?,?,?,?)`
	// 揽收晚到时，补用当前包裹此前已入库且发生时间不早于揽收的最高状态；不会把旧运单移到当前包裹。
	HGSimTrackingAheadSQL = `SELECT stage,occurred_at FROM commerce_sim_tracking FORCE INDEX (idx_commerce_sim_tracking_stage)
		WHERE shipment_id=? AND stage>1 AND occurred_at>=? AND inactive=FALSE
		ORDER BY stage DESC,occurred_at DESC,id DESC LIMIT 1`
	HGSimShipmentStageSQL = `UPDATE commerce_sim_shipment SET stage=?,accepted_at=?,last_occurred_at=?
		WHERE shipment_id=? AND stage=? AND pickup_status IN ('CONFIRMED','NONE')`
	HGSimCommerceShippedSQL = `UPDATE commerce_order SET status=3,carrier=?,tracking_number=?,shipped_at=?
		WHERE trade_order_id=? AND checkout_mode=2 AND status=2`
	// 轨迹始终按该包裹的发生时间及自增 PK 倒序，每次只取 51 条；筛选边界与索引同序。
	HGSimTrackingPageSQL = `SELECT id,event_id,stage,occurred_at,received_at FROM commerce_sim_tracking FORCE INDEX (idx_commerce_sim_tracking_page)
		WHERE shipment_id=? AND (occurred_at<? OR (occurred_at=? AND id<?)) AND inactive=FALSE AND stage<=?
		ORDER BY occurred_at DESC,id DESC LIMIT 51`
	// 独立签名验收只核对本次隔离夹具生成的订单、两封运单及事件。
	HGSimFixtureActiveShipmentSQL = `SELECT f.state,f.active_shipment_id,f.refund_blocked,f.delivered_at,s.version
		FROM commerce_sim_fulfillment f JOIN commerce_sim_order s ON s.order_id=f.order_id WHERE f.order_id=?`
	HGSimFixtureCancelledShipmentSQL = `SELECT shipment_id,carrier_code,waybill_no FROM commerce_sim_shipment
		WHERE order_id=? AND pickup_status='CANCELLED' AND waybill_no IS NOT NULL ORDER BY created_at DESC,shipment_id DESC LIMIT 1`
	HGSimFixtureTrackingActiveSQL = `SELECT inactive FROM commerce_sim_tracking WHERE shipment_id=? AND event_id=?`
)
