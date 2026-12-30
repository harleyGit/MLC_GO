package SQLQueriesPackage

// HGMembershipFixtureIsolatedSQL 核对测试实例实际数据目录、网络限制及严格写入模式。
const HGMembershipFixtureIsolatedSQL = `SELECT @@datadir=? AND @@skip_networking=1 AND FIND_IN_SET('STRICT_TRANS_TABLES',@@sql_mode)>0`

// HGMembershipFixtureCountsSQL 仅用于隔离验收，按用户及事件 key 的索引验证同事务写入结果。
const HGMembershipFixtureCountsSQL = `SELECT
	(SELECT COUNT(*) FROM membership_exp_ledgers WHERE user_id=?),
	(SELECT COUNT(*) FROM membership_event_inbox WHERE user_id=?),
	(SELECT COUNT(*) FROM membership_daily_counters WHERE user_id=?),
	(SELECT COUNT(*) FROM outbox_event WHERE event_key=? AND event_name='membership.experience.changed')`
