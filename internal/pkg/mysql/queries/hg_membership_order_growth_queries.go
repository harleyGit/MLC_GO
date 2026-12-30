package SQLQueriesPackage

const (
	// HGMembershipOrderGrowthCreateSQL 在订单完成事务按订单主键冻结净额、用户及规则时点。
	HGMembershipOrderGrowthCreateSQL = `INSERT INTO membership_order_growth(order_id,user_id,completion_cent,net_cent,completed_at,source_version,changed_at)
		VALUES (?,?,?,?,?,?,?)`
	// HGMembershipOrderGrowthRefundSQL 退款只推进此前登记的订单；业务事务已持有订单锁。
	HGMembershipOrderGrowthRefundSQL = `UPDATE membership_order_growth SET net_cent=?,source_version=?,changed_at=?
		WHERE order_id=? AND user_id=? AND source_version<? AND net_cent>?`
	// HGMembershipOrderGrowthLockSQL 从订单主键读取最新权威事实；消费者先锁已存在的用户行。
	HGMembershipOrderGrowthLockSQL = `SELECT completion_cent,net_cent,completed_at,source_version,changed_at,processed_version,remaining_exp
		FROM membership_order_growth WHERE order_id=? AND user_id=? FOR UPDATE`
	// HGMembershipOrderGrowthReadSQL 供消费者普通一致性读核对权威版本，不加行锁、不占用户写锁。
	HGMembershipOrderGrowthReadSQL = `SELECT net_cent,processed_version,source_version
		FROM membership_order_growth WHERE order_id=? AND user_id=?`
	// HGMembershipOrderGrowthProcessedSQL 推进原订单对此成长投影已经覆盖的版本。
	HGMembershipOrderGrowthProcessedSQL = `UPDATE membership_order_growth SET processed_version=?,remaining_exp=? WHERE order_id=? AND processed_version=?`
	// HGMembershipOrderOriginalRewardSQL 用原业务唯一键取回不可变奖励及规则版本。
	HGMembershipOrderOriginalRewardSQL = `SELECT delta,rule_version FROM membership_exp_ledgers WHERE user_id=? AND grant_key=?`
	// HGMembershipOrderRewardRuleSQL 点查原规则版本，退款不受后来规则发布影响。
	HGMembershipOrderRewardRuleSQL = `SELECT reward_exp,spend_step_cent FROM membership_growth_rules WHERE rule_code='order_completed' AND rule_version=?`
)
