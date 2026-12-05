package SQLQueriesPackage

// 方案列表上限为每家 50 个方案与每方案 20 个版本；写入持店铺锁，读用店铺/方案复合键。
const (
	HGCommercePlansSQL = `SELECT p.plan_id,p.version,p.name,p.level,p.duration_days,p.discount_bps,p.discount_cap_cent
		FROM commerce_membership_plan p WHERE p.merchant_id=? AND NOT EXISTS(SELECT 1 FROM commerce_membership_plan n
		WHERE n.plan_id=p.plan_id AND n.version>p.version) ORDER BY p.plan_id LIMIT 51`
	HGCommercePlanCountSQL   = `SELECT COUNT(DISTINCT plan_id) FROM commerce_membership_plan WHERE merchant_id=?`
	HGCommercePlanVersionSQL = `SELECT version FROM commerce_membership_plan WHERE merchant_id=? AND plan_id=? ORDER BY version DESC LIMIT 1`
	HGCommercePlanInsertSQL  = `INSERT INTO commerce_membership_plan(plan_id,version,merchant_id,name,level,duration_days,discount_bps,discount_cap_cent)
		VALUES(?,?,?,?,?,?,?,?)`
	// 仅验证本次最多 500 个 SKU 的方案版本；以方案主键检索，不能跨店。
	HGCommerceValidatePlansSQL = `SELECT COUNT(*)
		FROM JSON_TABLE(?, '$[*]' COLUMNS(plan VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin PATH '$.plan',plan_version INT PATH '$.planVersion')) j
		JOIN commerce_membership_plan p ON p.plan_id=j.plan AND p.version=j.plan_version AND p.merchant_id=?`
	HGCommerceMembershipQuoteSQL = `SELECT p.merchant_id,v.title,s.sku_code,s.specs_json,COALESCE(o.price_cent,s.price_cent),COALESCE(i.available,0),
		mp.plan_id,mp.version,mp.level,mp.duration_days,mp.discount_bps,mp.discount_cap_cent
		FROM commerce_product p JOIN mall_merchant m ON m.merchant_id=p.merchant_id AND m.status=1
		JOIN commerce_category c ON c.id=p.category_id AND c.status=1 AND c.regulated=0
		JOIN commerce_product_version v ON v.product_id=p.product_id AND v.content_version=p.published_version AND v.product_type='MEMBERSHIP_CARD'
		JOIN commerce_sku s ON s.product_id=p.product_id AND s.content_version=p.published_version AND s.sku_id=?
		JOIN commerce_membership_plan mp ON mp.plan_id=s.membership_plan_id AND mp.version=s.membership_plan_version AND mp.merchant_id=p.merchant_id
		LEFT JOIN commerce_inventory i ON i.product_id=p.product_id AND i.sku_code=s.sku_code
		LEFT JOIN commerce_sku_offer o ON o.product_id=s.product_id AND o.sku_code=s.sku_code
		WHERE p.product_id=? AND p.sale_status='ON_SHELF' AND p.published_version>0 AND COALESCE(o.disabled,0)=0`
	HGCommerceMembershipOrderSQL = `INSERT INTO commerce_membership_order(order_id,plan_id,plan_version,level,duration_days,discount_bps,discount_cap_cent)
		VALUES(?,?,?,?,?,?,?)`
	HGCommerceMembershipOrderReadSQL = `SELECT plan_id,plan_version,level,duration_days,discount_bps,discount_cap_cent
		FROM commerce_membership_order WHERE order_id=?`
	// 买家用户行串行化本人的购物车及会员权益续期；索引为 users.user_id 唯一键。
	HGCommerceBuyerLockSQL = `SELECT user_id FROM users WHERE user_id=? FOR UPDATE`
	HGCommerceGrantTailSQL = `SELECT valid_until FROM commerce_membership_grant
		WHERE user_id=? AND merchant_id=? AND level=? AND revoked=0 AND valid_until>UTC_TIMESTAMP(3)
		ORDER BY valid_until DESC LIMIT 1 FOR UPDATE`
	HGCommerceGrantInsertSQL = `INSERT INTO commerce_membership_grant
		(order_id,user_id,merchant_id,level,valid_from,valid_until,discount_bps,discount_cap_cent) VALUES(?,?,?,?,?,?,?,?)`
	HGCommerceGrantRefundLockSQL = `SELECT revoked,level,valid_until FROM commerce_membership_grant WHERE order_id=? FOR UPDATE`
	HGCommerceGrantUsedSQL       = `SELECT 1 FROM commerce_order WHERE membership_grant_id=? AND status IN (1,2,3,4) LIMIT 1 FOR UPDATE`
	HGCommerceGrantLaterSQL      = `SELECT EXISTS(SELECT 1 FROM commerce_membership_grant
		WHERE user_id=? AND merchant_id=? AND level=? AND valid_until>? AND revoked=0 AND order_id<>? LIMIT 1)`
	HGCommerceGrantRefundSQL = `UPDATE commerce_membership_grant SET revoked=1 WHERE order_id=? AND revoked=0`
	// 有效权益通过用户/店铺/有效期索引。不同等级不叠加，选择实付比例最低的一份。
	HGCommerceActiveGrantSQL = `SELECT order_id,discount_bps,discount_cap_cent FROM commerce_membership_grant
		WHERE user_id=? AND merchant_id=? AND revoked=0 AND valid_from<=UTC_TIMESTAMP(3) AND valid_until>UTC_TIMESTAMP(3)
		ORDER BY discount_bps,valid_until DESC,order_id LIMIT 1`
	HGCommerceActiveGrantLockSQL = HGCommerceActiveGrantSQL + ` FOR UPDATE`
	HGCommerceMyGrantsSQL        = `SELECT g.order_id,g.merchant_id,g.level,g.discount_bps,g.valid_from,g.valid_until,g.revoked
		FROM commerce_membership_grant g WHERE g.user_id=? ORDER BY g.valid_until DESC,g.order_id LIMIT 50`
)
