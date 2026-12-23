package SQLQueriesPackage

const (
	// HGSimDeploymentSQL 在启用服务前点查单例部署标记，不能把相同环境名当作独占库证明。
	HGSimDeploymentSQL = `SELECT 1 FROM commerce_sim_deployment WHERE id=1 AND deployment_id=? AND environment=?`
	// 表的 CURRENT_TIMESTAMP 与命令中的 UTC_TIMESTAMP 必须同口径；全局值影响连接池随后打开的会话。
	HGSimUTCConfigSQL = `SELECT @@GLOBAL.time_zone IN ('+00:00','UTC','Etc/UTC')
		AND @@SESSION.time_zone IN ('+00:00','UTC','Etc/UTC')`

	// HGSimCommandReadSQL 按主体/操作/请求唯一键读取已提交的首次结果，避免异参重放。
	HGSimCommandReadSQL = `SELECT request_hash,resource_id FROM commerce_sim_command WHERE actor_id=? AND operation=? AND request_id=?`
	// HGSimCommandInsertSQL 必须加入拥有原业务事实的同一短事务。
	HGSimCommandInsertSQL = `INSERT INTO commerce_sim_command(actor_id,operation,request_id,request_hash,resource_id) VALUES(?,?,?,?,?)`
	// HGSimStateLogInsertSQL 按订单版本写一次审计，必须同事务写入权威状态与 Outbox。
	HGSimStateLogInsertSQL = `INSERT INTO commerce_sim_state_log(order_id,version,action_code,actor_id,request_id,trace_id,from_state,to_state) VALUES(?,?,?,?,?,?,?,?)`
	// HGSimInboxInsertSQL 消费者与 event_id 去重必须与本次消费效果共用短事务。
	HGSimInboxInsertSQL = `INSERT INTO commerce_sim_inbox(consumer,event_id) VALUES (?,?)`

	// 下列查询仅供独占 MySQL 夹具使用，均通过测试生成的唯一业务键限制写入和清理。
	HGSimFixtureRegisterDeploymentSQL = `INSERT INTO commerce_sim_deployment(id,deployment_id,environment) VALUES (1,?,?)`
	HGSimFixtureRemoveDeploymentSQL   = `DELETE FROM commerce_sim_deployment WHERE id=1 AND deployment_id=?`
	HGSimFixtureDeleteCommandsSQL     = `DELETE FROM commerce_sim_command WHERE actor_id=?`
	HGSimFixtureDeleteStateLogSQL     = `DELETE FROM commerce_sim_state_log WHERE order_id=?`
	HGSimFixtureCountOutboxSQL        = `SELECT COUNT(*) FROM outbox_event WHERE topic=? AND event_key=?`
	HGSimFixtureDeleteOutboxSQL       = `DELETE FROM outbox_event WHERE topic=? AND event_key=?`
	HGSimFixtureDeleteInboxSQL        = `DELETE FROM commerce_sim_inbox WHERE consumer=? AND event_id=?`
	// 仅变更单一隔离测试连接，用于验证非 UTC 会话不能装配交易。
	HGSimFixtureSetTimeZoneSQL = `SET SESSION time_zone=?`
)
