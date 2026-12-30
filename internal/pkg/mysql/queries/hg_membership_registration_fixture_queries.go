package SQLQueriesPackage

const (
	// HGMembershipRegistrationFixtureNoCurrentSQL 仅在隔离验收连接内遮蔽真实配置，模拟缺少生效等级版本。
	HGMembershipRegistrationFixtureNoCurrentSQL = `CREATE TEMPORARY TABLE membership_level_current (
		id TINYINT UNSIGNED NOT NULL PRIMARY KEY, config_version BIGINT UNSIGNED NOT NULL
	) ENGINE=InnoDB`
	// HGMembershipRegistrationFixtureDeleteProfileSQL 按主键清理本次验收创建的独立合成用户快照。
	HGMembershipRegistrationFixtureDeleteProfileSQL = `DELETE FROM membership_user_profiles WHERE user_id=?`
)
