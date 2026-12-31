package SQLQueriesPackage

// HGMembershipFixtureInsertDisabledRuleSQL 在独立验收库写入未来生效的停用规则版本，测试当前业务不受影响。
const HGMembershipFixtureInsertDisabledRuleSQL = `INSERT INTO membership_growth_rules
	(rule_code,rule_version,rule_name,reward_exp,spend_step_cent,period_type,max_daily_count,max_daily_exp,enabled,effective_at)
	VALUES ('order_completed',98,'停用测试',1,1000,'SOURCE',0,200,FALSE,?) ON DUPLICATE KEY UPDATE rule_version=rule_version`

// HGMembershipFixtureIsolatedSQL 核对测试实例实际数据目录、网络限制及严格写入模式。
const HGMembershipFixtureIsolatedSQL = `SELECT @@datadir=? AND @@skip_networking=1 AND FIND_IN_SET('STRICT_TRANS_TABLES',@@sql_mode)>0`

// HGMembershipFixtureConsumerSQL 模拟其他消费者先处理同一事件，校验成长读取必须限制消费入口。
const HGMembershipFixtureConsumerSQL = `INSERT INTO membership_event_inbox(user_id,consumer_name,event_id,grant_key,payload_hash,processed_at)
	VALUES (?,'membership_subscription',?,REPEAT('g',32),REPEAT('h',32),UTC_TIMESTAMP(3))`

// HGMembershipFixtureUserIDSQL 只在独占验收库按用户唯一键定位回填断点。
const HGMembershipFixtureUserIDSQL = `SELECT id FROM users WHERE user_id=?`

// HGMembershipFixtureProfileCountSQL 只在独立库验证指定用户的档案主键。
const HGMembershipFixtureProfileCountSQL = `SELECT COUNT(*) FROM membership_user_profiles WHERE user_id=?`

// HGMembershipFixtureCountsSQL 仅用于隔离验收，按用户及事件 key 的索引验证同事务写入结果。
const HGMembershipFixtureCountsSQL = `SELECT
	(SELECT COUNT(*) FROM membership_exp_ledgers WHERE user_id=?),
	(SELECT COUNT(*) FROM membership_event_inbox WHERE user_id=?),
	(SELECT COUNT(*) FROM membership_daily_counters WHERE user_id=?),
	(SELECT COUNT(*) FROM outbox_event WHERE event_key=? AND event_name='membership.experience.changed')`
