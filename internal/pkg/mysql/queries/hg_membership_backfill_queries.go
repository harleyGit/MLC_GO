package SQLQueriesPackage

const (
	// HGMembershipBackfillStartSQL 固定首次执行时的自增主键上界，重复执行保留 checkpoint。
	HGMembershipBackfillStartSQL = `INSERT INTO membership_backfill_checkpoints(job_name,target_id,last_id)
		VALUES (?,COALESCE((SELECT id FROM users ORDER BY id DESC LIMIT 1),0),0)
		ON DUPLICATE KEY UPDATE job_name=membership_backfill_checkpoints.job_name`
	// HGMembershipBackfillCheckpointSQL 串行化相同回填任务，不锁其他任务或线上读写。
	HGMembershipBackfillCheckpointSQL = `SELECT target_id,last_id FROM membership_backfill_checkpoints WHERE job_name=? FOR UPDATE`
	// HGMembershipBackfillUserIDsSQL 先按主键限量，涵盖旧空标识行，避免稀疏过滤放大扫描。共享锁仅持有本批账号。
	HGMembershipBackfillUserIDsSQL = `SELECT id FROM users WHERE id>? AND id<=? ORDER BY id LIMIT ? FOR SHARE`
	// HGMembershipBackfillInsertSQL 只写本批主键范围的合法用户。重复键保留原快照，包括余额、等级及版本。
	HGMembershipBackfillInsertSQL = `INSERT INTO membership_user_profiles(user_id,level_config_version,created_at,updated_at)
		SELECT u.user_id,c.config_version,UTC_TIMESTAMP(3),UTC_TIMESTAMP(3)
		FROM users u JOIN membership_level_current c ON c.id=1
		WHERE u.id>? AND u.id<=? AND u.user_id IS NOT NULL AND u.user_id<>''
		ORDER BY u.id ON DUPLICATE KEY UPDATE version=membership_user_profiles.version`
	// HGMembershipBackfillVersionSQL 核实生效配置，防止配置缺失时无效推进。
	HGMembershipBackfillVersionSQL = `SELECT config_version FROM membership_level_current WHERE id=1 FOR SHARE`
	// HGMembershipBackfillAdvanceSQL 与本批初始快照同事务推进，提交异常重复运行会从权威水位恢复。
	HGMembershipBackfillAdvanceSQL = `UPDATE membership_backfill_checkpoints SET last_id=?,updated_at=UTC_TIMESTAMP(3) WHERE job_name=? AND last_id=?`
)
