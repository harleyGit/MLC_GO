package SQLQueriesPackage

const (
	// HGMembershipPlansSQL 从主键有序读取全部套餐，运营配置为小表，限制 50 行。
	HGMembershipPlansSQL = `SELECT plan_code,membership_type,duration_days,price_cent,version,enabled,sort_order
		FROM membership_plans ORDER BY sort_order,plan_code LIMIT 50`
	HGMembershipPlanSQL = `SELECT plan_code,membership_type,duration_days,price_cent,version,enabled,sort_order
		FROM membership_plans WHERE plan_code=?`

	// HGSimMembershipQuoteCatalogSQL 仅允许绑定平台套餐且已上架的 MEMBERSHIP_CARD SKU 进入免地址收银台。
	HGSimMembershipQuoteCatalogSQL = `SELECT p.merchant_id,v.title,s.sku_code,s.specs_json,COALESCE(o.price_cent,s.price_cent),
		COALESCE(i.available,0),p.published_version,COALESCE(o.version,0),UTC_TIMESTAMP(3),m.plan_code
		FROM membership_plan_sku m JOIN commerce_sku s ON s.sku_id=m.sku_id
		JOIN commerce_product p ON p.product_id=s.product_id AND p.sale_status='ON_SHELF' AND p.published_version=s.content_version
		JOIN mall_merchant sh ON sh.merchant_id=p.merchant_id AND sh.status=1
		JOIN commerce_category c ON c.id=p.category_id AND c.status=1 AND c.regulated=0
		JOIN commerce_product_version v ON v.product_id=p.product_id AND v.content_version=s.content_version AND v.product_type='MEMBERSHIP_CARD'
		LEFT JOIN commerce_inventory i ON i.product_id=s.product_id AND i.sku_code=s.sku_code
		LEFT JOIN commerce_sku_offer o ON o.product_id=s.product_id AND o.sku_code=s.sku_code
		WHERE s.sku_id=? AND p.product_id=? AND COALESCE(o.disabled,0)=0`

	// HGMembershipPlanCatalogSQL 仅展示当前套餐版本已绑定在售 SKU 的套餐，最多 50 行。
	HGMembershipPlanCatalogSQL = `SELECT p.plan_code,p.membership_type,p.duration_days,p.price_cent,p.version,p.enabled,p.sort_order
		FROM membership_plans p WHERE p.enabled=1 AND EXISTS (
			SELECT 1 FROM membership_plan_sku m JOIN commerce_sku s ON s.sku_id=m.sku_id
			JOIN commerce_product c ON c.product_id=s.product_id AND c.sale_status='ON_SHELF' AND c.published_version=s.content_version
			JOIN commerce_product_version v ON v.product_id=c.product_id AND v.content_version=c.published_version AND v.product_type='MEMBERSHIP_CARD'
			JOIN mall_merchant sh ON sh.merchant_id=c.merchant_id AND sh.status=1
			JOIN commerce_category cat ON cat.id=c.category_id AND cat.status=1 AND cat.regulated=0
			JOIN commerce_inventory i ON i.product_id=s.product_id AND i.sku_code=s.sku_code AND i.available>0
			LEFT JOIN commerce_sku_offer o ON o.product_id=s.product_id AND o.sku_code=s.sku_code
			WHERE m.plan_code=p.plan_code AND m.plan_version=p.version AND COALESCE(o.disabled,0)=0
			AND COALESCE(o.price_cent,s.price_cent)=p.price_cent
		) ORDER BY p.sort_order,p.plan_code LIMIT 50`
	HGMembershipSKUForPlanSQL = `SELECT s.sku_id,s.product_id,COALESCE(o.price_cent,s.price_cent),COALESCE(i.available,0),UTC_TIMESTAMP(3)
		FROM membership_plan_sku m JOIN commerce_sku s ON s.sku_id=m.sku_id
		JOIN commerce_product c ON c.product_id=s.product_id AND c.sale_status='ON_SHELF' AND c.published_version=s.content_version
		JOIN commerce_product_version v ON v.product_id=c.product_id AND v.content_version=c.published_version AND v.product_type='MEMBERSHIP_CARD'
		JOIN mall_merchant sh ON sh.merchant_id=c.merchant_id AND sh.status=1
		JOIN commerce_category cat ON cat.id=c.category_id AND cat.status=1 AND cat.regulated=0
		JOIN commerce_inventory i ON i.product_id=s.product_id AND i.sku_code=s.sku_code AND i.available>0
		LEFT JOIN commerce_sku_offer o ON o.product_id=s.product_id AND o.sku_code=s.sku_code
		WHERE m.plan_code=? AND m.plan_version=? AND COALESCE(o.disabled,0)=0 AND COALESCE(o.price_cent,s.price_cent)=?
		ORDER BY s.sku_id LIMIT 1`

	// HGMembershipSubReadSQL 按主键读取当前付费状态。
	HGMembershipSubReadSQL = `SELECT user_id,membership_type,status,effective_at,expire_at,paid_price_cent,paid_duration_days,version
		FROM membership_subscriptions WHERE user_id=?`
	HGMembershipSubLockSQL = HGMembershipSubReadSQL + ` FOR UPDATE`
	// HGMembershipSubUpsertSQL 只在持有用户行锁的事务内调用，保留原 created_at 并递增版本。
	HGMembershipSubUpsertSQL = `INSERT INTO membership_subscriptions
		(user_id,membership_type,status,effective_at,expire_at,paid_price_cent,paid_duration_days,version,created_at,updated_at)
		VALUES (?,?,?,?,?,?,?,?,UTC_TIMESTAMP(3),UTC_TIMESTAMP(3))
		ON DUPLICATE KEY UPDATE membership_type=VALUES(membership_type),status=VALUES(status),effective_at=VALUES(effective_at),
		expire_at=VALUES(expire_at),paid_price_cent=VALUES(paid_price_cent),paid_duration_days=VALUES(paid_duration_days),
		version=membership_subscriptions.version+1,updated_at=UTC_TIMESTAMP(3)`

	// HGMembershipSubLedgerInsertSQL 追加付费会员变更流水，履约唯一键与订单变更类型双唯一索引防重。
	HGMembershipSubLedgerInsertSQL = `INSERT INTO membership_subscription_ledgers
		(user_id,order_id,order_item_id,fulfillment_key,change_type,membership_type,duration_days,amount_cent,effective_at,expire_at,subscription_version,created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,UTC_TIMESTAMP(3))`
	// HGMembershipSubLedgerByOrderSQL 核对某订单是否已开通或已撤销。
	HGMembershipSubLedgerByOrderSQL = `SELECT membership_type,duration_days,effective_at,expire_at
		FROM membership_subscription_ledgers WHERE order_id=? AND change_type IN ('ACTIVATE','RENEW','UPGRADE')`
	HGMembershipSubRevokeExistsSQL = `SELECT ledger_id FROM membership_subscription_ledgers WHERE order_id=? AND change_type='REVOKE'`
	// HGMembershipSubLedgerPageSQL 按 (user_id,ledger_id) 倒序读取 21 条游标页。
	HGMembershipSubLedgerPageSQL = `SELECT ledger_id,order_id,change_type,membership_type,duration_days,amount_cent,effective_at,expire_at,subscription_version,created_at
		FROM membership_subscription_ledgers FORCE INDEX (idx_membership_sub_ledger_user) WHERE user_id=?`
	HGMembershipSubLedgerBeforeSQL = ` AND ledger_id<?`
	HGMembershipSubLedgerOrderSQL  = ` ORDER BY ledger_id DESC LIMIT 21`

	// HGMembershipPurchaseQuoteSQL 以报价主键和买家精确身份限制会员下单入口。
	HGMembershipPurchaseQuoteSQL = `SELECT address_id='' FROM commerce_sim_quote WHERE quote_id=? AND buyer_id=?`
	// HGMembershipIsVirtualOrderSQL 付款提交后按订单主键判断是否需要即时履约。
	HGMembershipIsVirtualOrderSQL = `SELECT EXISTS(SELECT 1 FROM membership_order_fulfillment WHERE order_id=?)`
	// HGMembershipOrderFulfillmentLockSQL 锁定商城订单行，与支付/退款/取消共用同一把首锁。
	HGMembershipOrderFulfillmentLockSQL = `SELECT user_id FROM commerce_order WHERE trade_order_id=? AND checkout_mode=2 FOR UPDATE`
	// 已持有 commerce_order 行锁，payment_status 与订单状态同锁更新，此处无需二次加锁。
	HGMembershipPaymentStatusReadSQL = `SELECT p.payment_status FROM commerce_sim_order s
		JOIN payment_order p ON p.payment_id=s.payment_id AND p.trade_order_id=s.order_id
		WHERE s.order_id=? AND BINARY p.user_id=BINARY ? AND p.amount=? AND p.currency='CNY'
		AND p.payment_type='VIRTUAL_CARD' AND p.channel='MLC_VIRTUAL_BANK'`
	// HGMembershipFulfillmentUserSQL 在锁定订单前读取履约快照归属用户。
	HGMembershipFulfillmentUserSQL = `SELECT user_id FROM membership_order_fulfillment WHERE order_id=?`
	// HGMembershipOtherPendingTypeSQL 用买家与状态索引短路检查相冲突的已付款订单。
	HGMembershipOtherPendingTypeSQL = `SELECT EXISTS(SELECT 1 FROM membership_order_fulfillment
		WHERE user_id=? AND status IN ('PENDING','FAILED') AND membership_type<>? LIMIT 1)`
	// HGMembershipPlanSKUBindingSQL 用于创建订单前冻结套餐、版本与 SKU 绑定。
	HGMembershipPlanSKUBindingSQL = `SELECT p.plan_code,p.version,p.membership_type,p.duration_days,p.price_cent,p.enabled,p.sort_order
		FROM membership_plan_sku m JOIN membership_plans p ON p.plan_code=m.plan_code
		WHERE m.sku_id=? AND p.version=m.plan_version`

	// HGMembershipFulfillmentInsertSQL 在订单创建事务写入 PENDING_PAYMENT 快照，冻结套餐与实付金额。
	HGMembershipFulfillmentInsertSQL = `INSERT INTO membership_order_fulfillment
		(order_id,order_item_id,fulfillment_key,user_id,plan_code,plan_version,membership_type,duration_days,price_cent,quote_kind,status,next_attempt_at,created_at,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?, 'PENDING_PAYMENT',UTC_TIMESTAMP(3),UTC_TIMESTAMP(3),UTC_TIMESTAMP(3))`
	HGMembershipFulfillmentByOrderSQL = `SELECT order_id,order_item_id,fulfillment_key,user_id,plan_code,plan_version,membership_type,duration_days,price_cent,quote_kind,status,attempts,next_attempt_at,failure_code,completed_at,created_at,updated_at
		FROM membership_order_fulfillment WHERE order_id=?`
	HGMembershipFulfillmentLockSQL = HGMembershipFulfillmentByOrderSQL + ` FOR UPDATE`
	// HGMembershipFulfillmentMarkPaidSQL 在原支付事务内把 PENDING_PAYMENT 推进到 PENDING，创建即刻可履约凭证。
	HGMembershipFulfillmentMarkPaidSQL = `UPDATE membership_order_fulfillment SET status='PENDING',next_attempt_at=UTC_TIMESTAMP(3),updated_at=UTC_TIMESTAMP(3)
		WHERE order_id=? AND status='PENDING_PAYMENT'`
	HGMembershipFulfillmentCompleteSQL = `UPDATE membership_order_fulfillment SET status='COMPLETED',failure_code='',completed_at=UTC_TIMESTAMP(3),updated_at=UTC_TIMESTAMP(3)
		WHERE order_id=? AND status IN ('PENDING','FAILED')`
	// 失败退避按次数指数增长并封顶 300 秒，避免永久冲突订单每轮重试打满数据库。
	HGMembershipFulfillmentFailBackoffSQL = `UPDATE membership_order_fulfillment SET status='FAILED',attempts=LEAST(attempts+1,65535),failure_code=?,
		next_attempt_at=TIMESTAMPADD(SECOND,1 << LEAST(attempts,8),UTC_TIMESTAMP(3)),updated_at=UTC_TIMESTAMP(3)
		WHERE order_id=? AND status IN ('PENDING','FAILED')`
	HGMembershipUserOrderPageSQL = `SELECT m.order_id,m.plan_code,m.plan_version,m.membership_type,m.duration_days,m.price_cent,m.quote_kind,m.status,p.payment_status,o.status,m.updated_at
		FROM membership_order_fulfillment m FORCE INDEX (idx_membership_fulfillment_user)
		JOIN payment_order p ON p.trade_order_id=m.order_id
		JOIN commerce_order o ON o.trade_order_id=m.order_id AND o.checkout_mode=2
		WHERE m.user_id=?`
	HGMembershipUserOrderBeforeSQL    = ` AND m.order_id<?`
	HGMembershipUserOrderPageOrderSQL = ` ORDER BY m.order_id DESC LIMIT 21`
	// HGMembershipFulfillmentRevokeSQL 退款或撤销时锁定最终状态，防止后续异步履约再次开通。
	HGMembershipFulfillmentRevokeSQL = `UPDATE membership_order_fulfillment SET status='REVOKED',updated_at=UTC_TIMESTAMP(3)
		WHERE order_id=? AND status IN ('PENDING_PAYMENT','PENDING','FAILED','COMPLETED')`
	HGMembershipFulfillmentCloseSQL = `UPDATE membership_order_fulfillment SET status='CLOSED',updated_at=UTC_TIMESTAMP(3)
		WHERE order_id=? AND status='PENDING_PAYMENT'`
	// HGMembershipFulfillmentQueueSQL 用 (status,next_attempt_at,order_id) 索引有界领取到期重试项，无 OFFSET。
	HGMembershipFulfillmentQueueSQL = `SELECT order_id FROM membership_order_fulfillment
		WHERE status IN ('PENDING','FAILED') AND next_attempt_at<=UTC_TIMESTAMP(3)
		ORDER BY next_attempt_at,order_id LIMIT 20`

	// HGMembershipExpireBatchSQL 扫描至多 500 个已到期但仍标 active 的订阅，走 (status,expire_at,user_id) 索引。
	HGMembershipExpireBatchSQL = `SELECT user_id,version FROM membership_subscriptions
		WHERE status='active' AND expire_at<=UTC_TIMESTAMP(3) ORDER BY expire_at,user_id LIMIT 500`
	HGMembershipExpireRowSQL = `UPDATE membership_subscriptions SET status='expired',membership_type='normal',version=version+1,updated_at=UTC_TIMESTAMP(3)
		WHERE user_id=? AND version=? AND status='active' AND expire_at<=UTC_TIMESTAMP(3)`
)
