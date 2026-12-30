package SQLQueriesPackage

const (
	// HGMembershipLevelsSQL 由当前版本指针读取至多七行，主键维持固定顺序。
	HGMembershipLevelsSQL = `SELECT l.config_version,l.level,l.level_name,l.minimum_experience
		FROM membership_level_current c JOIN membership_level_configs l ON l.config_version=c.config_version
		WHERE c.id=1 ORDER BY l.level LIMIT 7`

	// HGMembershipProfileSQL 按 users.user_id 唯一点查，未物化的历史用户读取初始快照。
	HGMembershipProfileSQL = `SELECT u.user_id,COALESCE(p.experience,0),COALESCE(p.level,0),
		COALESCE(p.level_config_version,c.config_version),COALESCE(p.version,0)
		FROM users u JOIN membership_level_current c ON c.id=1
		LEFT JOIN membership_user_profiles p ON p.user_id=u.user_id WHERE u.user_id=?`

	// HGMembershipRuleSQL 从 (rule_code,effective_at,rule_version) 索引读取生效版本，停用版本优先于旧的启用版本。
	HGMembershipRuleSQL = `SELECT rule_code,rule_version,rule_name,reward_exp,spend_step_cent,period_type,max_daily_count,max_daily_exp,enabled
		FROM membership_growth_rules WHERE rule_code=? AND effective_at<=?
		ORDER BY effective_at DESC,rule_version DESC LIMIT 1`

	// HGMembershipExperiencePageSQL 使用用户与序号联合索引，避免优化器选去重索引后再做排序。
	HGMembershipExperiencePageSQL = `SELECT ledger_id,rule_code,rule_version,source_type,delta,balance_after,level_before,level_after,occurred_at,created_at
		FROM membership_exp_ledgers FORCE INDEX (idx_membership_exp_user_page) WHERE user_id=?`
	HGMembershipExperienceBeforeSQL = ` AND ledger_id<?`
	HGMembershipExperienceLimitSQL  = ` ORDER BY ledger_id DESC LIMIT ?`
)
