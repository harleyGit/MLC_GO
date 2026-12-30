package SQLQueriesPackage

const (
	// HGMembershipKafkaFixtureTemporaryOutboxSQL 仅在独占测试连接中遮蔽同名表，防止派发其他业务事件。
	HGMembershipKafkaFixtureTemplateSQL = `CREATE TEMPORARY TABLE hg_outbox_template LIKE outbox_event`
	HGMembershipKafkaFixtureTemporaryOutboxSQL = `CREATE TEMPORARY TABLE outbox_event LIKE hg_outbox_template`
	// HGMembershipKafkaFixturePublishedSQL 在本次会话的临时表中读取最新已投递事件，验证原字节重放。
	HGMembershipKafkaFixturePublishedSQL = `SELECT payload FROM outbox_event WHERE event_key=? AND status='published' ORDER BY id DESC LIMIT 1`
)
