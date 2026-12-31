package SQLQueriesPackage

const (
	// HGMembershipUserLockSQL 先按用户唯一索引锁定规范身份，再写档案、每日计数和流水。
	HGMembershipUserLockSQL = `SELECT user_id FROM users WHERE user_id=? FOR UPDATE`
	// HGMembershipNowSQL 从权威库获取业务时刻，避免客户端时区或时钟影响日期和限额。
	HGMembershipNowSQL = `SELECT UTC_TIMESTAMP(3)`
	// HGMembershipProfileInitSQL 幂等初始化用户快照，调用方持有相同用户行锁或刚写入用户。
	HGMembershipProfileInitSQL = `INSERT INTO membership_user_profiles(user_id,level_config_version,created_at,updated_at)
		SELECT ?,config_version,UTC_TIMESTAMP(3),UTC_TIMESTAMP(3) FROM membership_level_current WHERE id=1
		ON DUPLICATE KEY UPDATE version=membership_user_profiles.version`
	// HGMembershipProfileForRewardSQL 在同一用户锁内读取一次已物化成长快照。
	HGMembershipProfileForRewardSQL = `SELECT user_id,experience,level,level_config_version,version
		FROM membership_user_profiles WHERE user_id=?`
	// HGMembershipProfileAdvanceSQL 单用户版本校验，不允许跨事务覆盖新成长事实。
	HGMembershipProfileAdvanceSQL = `UPDATE membership_user_profiles
		SET experience=?,level=?,level_config_version=?,version=version+1,updated_at=UTC_TIMESTAMP(3)
		WHERE user_id=? AND version=?`
	// HGMembershipInboxReadSQL 和 HGMembershipInboxInsertSQL 按用户、消费入口和事件 ID 去重。
	HGMembershipInboxReadSQL   = `SELECT grant_key FROM membership_event_inbox WHERE user_id=? AND consumer_name='membership_growth' AND event_id=?`
	HGMembershipInboxInsertSQL = `INSERT INTO membership_event_inbox(user_id,consumer_name,event_id,grant_key,created_at) VALUES (?,'membership_growth',?,?,UTC_TIMESTAMP(3))`
	// HGMembershipRewardReadSQL 按业务唯一键补读，独立于 Kafka 的事件 ID。
	HGMembershipRewardReadSQL = `SELECT ledger_id,delta FROM membership_exp_ledgers WHERE user_id=? AND grant_key=?`
	// HGMembershipRewardInsertSQL 写入不可变奖励凭证；失败时与档案、日计数及 Outbox 都回滚。
	HGMembershipRewardInsertSQL = `INSERT INTO membership_exp_ledgers
		(user_id,event_id,grant_key,rule_code,rule_version,source_type,source_id,delta,balance_before,balance_after,level_before,level_after,occurred_at,created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,UTC_TIMESTAMP(3))`
	// HGMembershipDailyRuleSQL 与 HGMembershipDailyAdvanceSQL 按用户日规则主键访问，由用户行锁串行化。
	HGMembershipDailyRuleSQL    = `SELECT grant_count,earned_exp FROM membership_daily_counters WHERE user_id=? AND business_date=? AND rule_code=?`
	HGMembershipDailyAdvanceSQL = `INSERT INTO membership_daily_counters(user_id,business_date,rule_code,grant_count,earned_exp) VALUES (?,?,?,1,?) AS incoming
		ON DUPLICATE KEY UPDATE grant_count=membership_daily_counters.grant_count+1,earned_exp=membership_daily_counters.earned_exp+incoming.earned_exp`
)
