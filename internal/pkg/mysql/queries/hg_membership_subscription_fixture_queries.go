package SQLQueriesPackage

const (
	// HGMembershipFixtureCardSQL 只修改本轮独占库新建商品的首个内容版本。
	HGMembershipFixtureCardSQL = `UPDATE commerce_product_version SET product_type='MEMBERSHIP_CARD' WHERE product_id=? AND content_version=1`
	// HGMembershipFixturePlanSQL 复制种子套餐为本轮独立套餐，防止多轮夹具选到不同店铺的 SKU。
	HGMembershipFixturePlanSQL = `INSERT INTO membership_plans(plan_code,membership_type,duration_days,price_cent,version,sort_order,enabled)
		SELECT ?,membership_type,duration_days,price_cent,version,sort_order,enabled FROM membership_plans WHERE plan_code=?`
	// HGMembershipFixtureBindSQL 为测试商品建立指定套餐的受控绑定。
	HGMembershipFixtureBindSQL = `INSERT INTO membership_plan_sku(sku_id,plan_code,plan_version) VALUES(?,?,1)`
	// HGMembershipFixtureExpirySQL 将本轮用户的订阅设置为到期边界，验证到期任务。
	HGMembershipFixtureExpirySQL = `UPDATE membership_subscriptions SET expire_at=UTC_TIMESTAMP(3) WHERE user_id=? AND status='active'`
)
