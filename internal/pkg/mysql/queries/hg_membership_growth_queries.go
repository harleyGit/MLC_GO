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

	// HGMembershipRuleSQL 使用 (rule_code,effective_at,rule_version) 索引和发布包唯一键。
	// 事件时间以左闭右开方式匹配 UTC 存储时刻。可信事件、来源和周期与 model.HGHasTrustedSource 同步。
	// 先选已生效的最新版本，再应用截止，避免新版本截止后恢复已被替代的旧开放区间。
	HGMembershipRuleSQL = `WITH event_time AS (SELECT ? AS rule_code,CAST(? AS DATETIME(6)) AS occurred_at),
		selected AS (SELECT r.rule_code,r.rule_version,r.rule_name,r.reward_exp,r.spend_step_cent,r.period_type,r.max_daily_count,r.max_daily_exp,r.end_at,
			r.enabled AND COALESCE((r.rule_code,r.event_type,r.source_type,r.period_type) IN (
				('daily_checkin','membership.checkin.requested','CHECKIN','DAILY'),
				('continuous_checkin','membership.checkin.streak.achieved','CHECKIN','SOURCE'),
				('video_like','membership.growth.qualified','VIDEO','SOURCE'),
				('order_completed','membership.growth.order_changed','ORDER','SOURCE')
			),0) AND (v.disabled_at IS NULL OR e.occurred_at<v.disabled_at) AS enabled
			FROM event_time e JOIN membership_growth_rules r ON r.rule_code=e.rule_code AND r.effective_at<=e.occurred_at
			LEFT JOIN membership_config_releases v ON v.config_type='growth_rule' AND v.version=r.rule_version
			WHERE (v.status IN ('legacy','published','disabled') AND v.effective_at<=e.occurred_at) OR (v.version IS NULL AND r.enabled=0)
			ORDER BY r.effective_at DESC,r.rule_version DESC LIMIT 1)
		SELECT r.rule_code,r.rule_version,r.rule_name,r.reward_exp,r.spend_step_cent,r.period_type,r.max_daily_count,r.max_daily_exp,r.enabled
		FROM selected r JOIN event_time e ON r.end_at IS NULL OR e.occurred_at<r.end_at`

	// HGMembershipConfigReleaseSQL 按发布包唯一键读取审批及摘要，兼容版本无审批记录。
	HGMembershipConfigReleaseSQL = `SELECT release_id,config_type,version,revision,status,effective_at,author,approver,approval_id,
		scope_type,scope_id,checksum,published_at,disabled_at FROM membership_config_releases WHERE config_type=? AND version=?`

	// HGMembershipConfigLevelsSQL 以版本主键顺序读完整门槛，固定最多七级。
	HGMembershipConfigLevelsSQL = `SELECT config_version,level,level_name,minimum_experience,code,effective_at
		FROM membership_level_configs WHERE config_version=? ORDER BY level LIMIT 7`

	hgMembershipConfigRuleFields = `SELECT rule_code,rule_version,rule_name,reward_exp,spend_step_cent,period_type,max_daily_count,max_daily_exp,enabled,
		effective_at,end_at,event_type,source_type,formula_type,dedup_policy,policy_json FROM membership_growth_rules`

	// HGMembershipConfigRuleSQL 按规则主键读取原授权版本，重放与退款不依赖当前启停状态。
	HGMembershipConfigRuleSQL = hgMembershipConfigRuleFields + ` WHERE rule_code=? AND rule_version=?`

	// HGMembershipConfigRulesSQL 仅用于核对小型配置表中的完整发布包，按规则编码有界读取，额外一行用于检测超限。
	HGMembershipConfigRulesSQL = hgMembershipConfigRuleFields + ` WHERE rule_version=? ORDER BY rule_code LIMIT ?`

	// HGMembershipExperiencePageSQL 使用用户与序号联合索引，避免优化器选去重索引后再做排序。
	HGMembershipExperiencePageSQL = `SELECT ledger_id,rule_code,rule_version,source_type,delta,balance_after,level_before,level_after,occurred_at,created_at
		FROM membership_exp_ledgers FORCE INDEX (idx_membership_exp_user_page) WHERE user_id=?`
	HGMembershipExperienceBeforeSQL = ` AND ledger_id<?`
	HGMembershipExperienceLimitSQL  = ` ORDER BY ledger_id DESC LIMIT ?`
)
