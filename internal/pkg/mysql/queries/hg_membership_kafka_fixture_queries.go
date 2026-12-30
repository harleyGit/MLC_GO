package SQLQueriesPackage

const (
	// HGMembershipKafkaFixtureInboxCountSQL 在已核验的隔离 MySQL 中按测试用户主键索引统计接收数。
	HGMembershipKafkaFixtureInboxCountSQL = `SELECT COUNT(*) FROM membership_event_inbox WHERE user_id=?`
	// HGMembershipKafkaFixtureLedgerCountSQL 按测试用户主键索引统计已提交成长流水。
	HGMembershipKafkaFixtureLedgerCountSQL = `SELECT COUNT(*) FROM membership_exp_ledgers WHERE user_id=?`
	// HGMembershipKafkaFixtureLedgerSumSQL 仅汇总本轮测试业务来源前缀的整数 EXP，核对用户日上限。
	HGMembershipKafkaFixtureLedgerSumSQL = `SELECT COALESCE(SUM(delta),0) FROM membership_exp_ledgers WHERE user_id=? AND source_id LIKE ?`
	// HGMembershipKafkaFixtureCleanOtherOutboxSQL 清理同一轮独立测试实例内其他测试主题遗留的待投递行。
	HGMembershipKafkaFixtureCleanOtherOutboxSQL = `DELETE FROM outbox_event WHERE topic<>?`
)
