package SQLQueriesPackage

const (
	// 上传和删除按 (owner_id,input_id) 精确访问；原件回执与清理预登记的撤销须同一事务提交。
	HGScanReadInputSQL   = `SELECT input_id,asset_id,sha256,mime,bytes,state,expires_at FROM scan_inputs WHERE owner_id=? AND input_id=?`
	HGScanLockInputSQL   = HGScanReadInputSQL + ` FOR UPDATE`
	HGScanInsertInputSQL = `INSERT INTO scan_inputs (owner_id,input_id,asset_id,sha256,mime,bytes,state,expires_at,created_at)
VALUES (?,?,?,?,?,?,'ready',?,UTC_TIMESTAMP(3)) ON DUPLICATE KEY UPDATE input_id=scan_inputs.input_id`
	HGScanRevokeInputSQL = `UPDATE scan_inputs SET state='deleting',mime='',bytes=0,sha256=UNHEX(REPEAT('00',32))
WHERE owner_id=? AND input_id=? AND state='ready'`

	// 作业按本人 ID 或本人幂等键精确读取。回执列固定顺序，结果对象 ID 只在服务端使用。
	hgScanJobColumns      = `SELECT job_id,operation,state,progress,expires_at,result_asset_id,result_mime,result_bytes,result_sha256,error_key,failed_page,request_hash FROM scan_jobs`
	HGScanReadJobSQL      = hgScanJobColumns + ` WHERE owner_id=? AND job_id=?`
	HGScanLockJobSQL      = HGScanReadJobSQL + ` FOR UPDATE`
	HGScanReadJobRetrySQL = hgScanJobColumns + ` WHERE owner_id=? AND idempotency_key=?`
	HGScanLockJobRetrySQL = HGScanReadJobRetrySQL + ` FOR UPDATE`
	HGScanInsertJobSQL    = `INSERT INTO scan_jobs (job_id,owner_id,idempotency_key,request_hash,spec_json,operation,pipeline,
state,available_at,expires_at,created_at,updated_at) VALUES (?,?,?,?,?,?,?,'queued',UTC_TIMESTAMP(3),?,UTC_TIMESTAMP(3),UTC_TIMESTAMP(3))
ON DUPLICATE KEY UPDATE job_id=scan_jobs.job_id`
	HGScanJobRefsSQL = `INSERT INTO scan_job_inputs (owner_id,job_id,input_id) VALUES (?,?,?)`

	// 每个输入最多保留 64 份引用。按次序锁输入后，用引用索引有界读取，不在事务内访问对象存储。
	HGScanDependentJobsSQL = `SELECT job_id FROM scan_job_inputs WHERE owner_id=? AND input_id=? ORDER BY job_id LIMIT 65`
	HGScanRevokeJobSQL     = `UPDATE scan_jobs SET state=?,spec_json=NULL,lease_token=NULL,lease_until=NULL,
result_mime=NULL,result_bytes=NULL,result_sha256=NULL,error_key=NULL,failed_page=NULL,updated_at=UTC_TIMESTAMP(3)
WHERE owner_id=? AND job_id=?`

	// 对象写入前登记回收。删除预登记只能在同一事务内随元数据提交，过期或已领取的对象不得被提交。
	HGScanStageObjectSQL  = `INSERT INTO scan_cleanup (asset_id,purpose,reason,state,available_at) VALUES (?,?,'staging','waiting',?)`
	HGScanCommitObjectSQL = `DELETE FROM scan_cleanup WHERE asset_id=? AND purpose=? AND reason='staging' AND state='waiting' AND available_at>UTC_TIMESTAMP(3)`
	HGScanRevokeObjectSQL = `INSERT INTO scan_cleanup (asset_id,purpose,reason,state,available_at) VALUES (?,?,'revoked','waiting',UTC_TIMESTAMP(3))`

	// Worker 每次按队列索引领取一项，计算和对象下载在事务外。回收过期租约也按索引限制为固定批次。
	HGScanClaimJobSQL = `SELECT job_id,spec_json,attempt,expires_at FROM scan_jobs
WHERE state='queued' AND available_at<=UTC_TIMESTAMP(3) AND expires_at>UTC_TIMESTAMP(3) AND attempt<3
ORDER BY available_at,job_id LIMIT 1 FOR UPDATE SKIP LOCKED`
	HGScanSetLeaseSQL = `UPDATE scan_jobs SET state='running',lease_token=?,lease_until=LEAST(?,expires_at),
attempt=attempt+1,progress=0,updated_at=UTC_TIMESTAMP(3) WHERE job_id=? AND state='queued' AND expires_at>UTC_TIMESTAMP(3)`
	HGScanWorkerInputSQL = `SELECT i.input_id,i.asset_id,i.sha256,i.mime,i.bytes,i.state,i.expires_at
FROM scan_jobs AS j JOIN scan_job_inputs AS ref ON ref.owner_id=j.owner_id AND ref.job_id=j.job_id
JOIN scan_inputs AS i ON i.owner_id=ref.owner_id AND i.input_id=ref.input_id
WHERE j.job_id=? AND j.state='running' AND j.lease_token=? AND j.lease_until>UTC_TIMESTAMP(3) AND j.expires_at>UTC_TIMESTAMP(3)
AND ref.input_id=? AND i.state='ready' AND i.expires_at>UTC_TIMESTAMP(3)`
	HGScanHeartbeatSQL = `UPDATE scan_jobs SET progress=?,lease_until=LEAST(?,expires_at),updated_at=UTC_TIMESTAMP(3)
WHERE job_id=? AND state='running' AND lease_token=? AND lease_until>UTC_TIMESTAMP(3) AND expires_at>UTC_TIMESTAMP(3) AND progress<=?`
	HGScanFinishJobSQL = `UPDATE scan_jobs SET state='succeeded',lease_token=NULL,lease_until=NULL,progress=100,
result_asset_id=?,result_mime=?,result_bytes=?,result_sha256=?,updated_at=UTC_TIMESTAMP(3)
WHERE job_id=? AND state='running' AND lease_token=? AND lease_until>UTC_TIMESTAMP(3) AND expires_at>UTC_TIMESTAMP(3)`
	HGScanFailJobSQL = `UPDATE scan_jobs SET state=?,lease_token=NULL,lease_until=NULL,available_at=?,
error_key=?,failed_page=?,updated_at=UTC_TIMESTAMP(3)
WHERE job_id=? AND state='running' AND lease_token=? AND lease_until>UTC_TIMESTAMP(3) AND expires_at>UTC_TIMESTAMP(3) AND attempt=?`
	HGScanRecoverJobsSQL = `UPDATE scan_jobs SET state=IF(attempt<3,'queued','failed'),
error_key=IF(attempt<3,NULL,'timeout'),lease_token=NULL,lease_until=NULL,available_at=UTC_TIMESTAMP(3),updated_at=UTC_TIMESTAMP(3)
WHERE state='running' AND lease_until<=UTC_TIMESTAMP(3) AND expires_at>UTC_TIMESTAMP(3) ORDER BY lease_until,job_id LIMIT 32`

	// 到期扫描分两步处理：有界读取后复用本人资源撤销事务。查询与删除之间的重入是幂等的。
	HGScanExpiredInputsSQL = `SELECT owner_id,input_id FROM scan_inputs
WHERE state='ready' AND expires_at<=UTC_TIMESTAMP(3) ORDER BY expires_at,owner_id,input_id LIMIT 8`
	HGScanExpiredJobsSQL = `SELECT owner_id,job_id FROM scan_jobs
WHERE state=? AND expires_at<=UTC_TIMESTAMP(3) ORDER BY expires_at,job_id LIMIT 8`

	// 物理回收只消费持久化撤销/预登记队列；过期租约以固定批次重新开放，保留重复失败记录以便排查。
	HGScanClaimCleanupSQL = `SELECT asset_id,purpose FROM scan_cleanup
WHERE state='waiting' AND available_at<=UTC_TIMESTAMP(3) AND attempt<12 ORDER BY available_at,asset_id LIMIT 1 FOR UPDATE SKIP LOCKED`
	HGScanSetCleanupLeaseSQL = `UPDATE scan_cleanup SET state='running',lease_token=?,lease_until=?,attempt=attempt+1 WHERE asset_id=? AND state='waiting'`
	HGScanFinishCleanupSQL   = `DELETE FROM scan_cleanup WHERE asset_id=? AND state='running' AND lease_token=? AND lease_until>UTC_TIMESTAMP(3)`
	HGScanDelayCleanupSQL    = `UPDATE scan_cleanup SET state=IF(attempt<12,'waiting','failed'),available_at=?,lease_token=NULL,lease_until=NULL
WHERE asset_id=? AND state='running' AND lease_token=? AND lease_until>UTC_TIMESTAMP(3)`
	HGScanRecoverCleanupSQL = `UPDATE scan_cleanup SET state=IF(attempt<12,'waiting','failed'),available_at=UTC_TIMESTAMP(3),lease_token=NULL,lease_until=NULL
WHERE state='running' AND lease_until<=UTC_TIMESTAMP(3) ORDER BY lease_until,asset_id LIMIT 32`
	HGScanMarkInputCleanedSQL = `UPDATE scan_inputs SET state='deleted',asset_id=NULL WHERE asset_id=? AND state='deleting'`
	HGScanMarkJobCleanedSQL   = `UPDATE scan_jobs SET state='deleted',result_asset_id=NULL,updated_at=UTC_TIMESTAMP(3) WHERE result_asset_id=? AND state='deleting'`

	// 墓碑从较晚的到期时间再保留 24 小时；先清作业引用，再对无引用的输入精确删除。
	HGScanFindRetiredJobsSQL     = `SELECT owner_id,job_id FROM scan_jobs WHERE state=? AND expires_at<=? ORDER BY expires_at,job_id LIMIT 8`
	HGScanDropJobRefsSQL         = `DELETE FROM scan_job_inputs WHERE owner_id=? AND job_id=?`
	HGScanDropJobTombstoneSQL    = `DELETE FROM scan_jobs WHERE owner_id=? AND job_id=? AND state IN ('deleted','cancelled') AND expires_at<=?`
	HGScanDropInputTombstonesSQL = `DELETE FROM scan_inputs
WHERE state='deleted' AND expires_at<=? AND NOT EXISTS
(SELECT 1 FROM scan_job_inputs AS ref WHERE ref.owner_id=scan_inputs.owner_id AND ref.input_id=scan_inputs.input_id)
ORDER BY expires_at,owner_id,input_id LIMIT 8`
)
