package SQLQueriesPackage

const (
	// 迁移门禁，不读取数据。任务唯一键绑定来源、资源；重复申请不延长撤销窗口。
	HGMediaRemovalSchemaSQL   = `SELECT job_id,storage_scope FROM media_removal_jobs LIMIT 0`
	HGAvatarUploadSchemaSQL   = `SELECT owner_id,file_name,storage_scope FROM user_avatar_uploads LIMIT 0`
	HGMediaRemovalScheduleSQL = `INSERT INTO media_removal_jobs
	  (source,resource_id,actor_id,storage_scope,object_key,second_key,phase,undo_until,execute_after)
	  VALUES (?,?,?,?,?,?,'record',DATE_ADD(NOW(3),INTERVAL 15 MINUTE),DATE_ADD(NOW(3),INTERVAL 15 MINUTE))
	  ON DUPLICATE KEY UPDATE job_id=job_id`
	hgMediaRemovalDeadlineSQL = `IF(phase='record' AND lease_token IS NULL AND undo_until>NOW(3),
	  CAST(UNIX_TIMESTAMP(undo_until)*1000 AS UNSIGNED),NULL)`
	HGMediaRemovalStateSQL    = `SELECT ` + hgMediaRemovalDeadlineSQL + ` FROM media_removal_jobs WHERE source=? AND resource_id=?`
	HGMediaRemovalLockTailSQL = ` FOR UPDATE`

	// 只按当前页最多 50 个复合唯一键返回状态和截止时间，不返回存储标识或操作者。
	HGMediaRemovalPageSQL = `SELECT source,resource_id,` + hgMediaRemovalDeadlineSQL + ` FROM media_removal_jobs WHERE (source,resource_id) IN (`
	HGMediaRemovalPageEnd = `)`
	// 管理操作仅撤销未到期且未领取的指定申请。新媒体的权限由锁定的会话和资产复核；
	// 旧来源只允许原上传者，避免把可猜的资源 ID 当作授权。
	hgMediaRemovalCancelSQL = `DELETE FROM media_removal_jobs WHERE source=? AND resource_id=?
	  AND phase='record' AND lease_token IS NULL AND undo_until>NOW(3) AND CAST(UNIX_TIMESTAMP(undo_until)*1000 AS UNSIGNED)=?`
	HGMediaRemovalCancelNewSQL    = hgMediaRemovalCancelSQL
	HGMediaRemovalCancelLegacySQL = hgMediaRemovalCancelSQL + ` AND actor_id=?`

	// 按 (storage_scope,execute_after,job_id) 领取一条；事务只保存租约，不能访问文件或对象存储。
	HGMediaRemovalClaimSQL = `SELECT job_id,source,resource_id,actor_id,object_key,second_key,phase,attempts
	  FROM media_removal_jobs WHERE storage_scope=? AND execute_after<=NOW(3)
	  AND (phase='file' OR undo_until<=NOW(3))
	  ORDER BY execute_after,job_id LIMIT 1 FOR UPDATE SKIP LOCKED`
	HGMediaRemovalLeaseSQL = `UPDATE media_removal_jobs SET lease_token=?,attempts=LEAST(attempts+1,120),
	  execute_after=DATE_ADD(NOW(3),INTERVAL 60 SECOND) WHERE job_id=?`
	HGMediaRemovalRetrySQL = `UPDATE media_removal_jobs SET lease_token=NULL,
	  execute_after=DATE_ADD(NOW(3),INTERVAL ? SECOND) WHERE job_id=? AND lease_token=?`
	// 删除登记和切换 file 阶段必须在同一事务提交；更新不到租约时回滚登记删除。
	HGMediaRemovalRecordDoneSQL = `UPDATE media_removal_jobs SET phase='file',attempts=0,lease_token=NULL,
	  execute_after=NOW(3) WHERE job_id=? AND phase='record' AND undo_until<=NOW(3) AND lease_token=?`
	HGMediaRemovalFileDoneSQL = `DELETE FROM media_removal_jobs WHERE job_id=? AND phase='file' AND lease_token=?`

	// 新媒体会话先加锁，关闭上传状态供重复提交使用，再按资源主键删除资产。不级联引用、业务或审计。
	HGMediaRemovalCloseSessionSQL = `UPDATE media_upload_sessions SET status='deleted',lease_token=NULL
	  WHERE asset_id=? AND object_key=? AND status IN ('ready','attached','failed')`
	HGMediaRemovalDeleteAssetSQL = `DELETE FROM media_assets
	  WHERE asset_id=? AND bucket=? AND object_key=? AND (sealed_key IS NULL OR sealed_key=?) AND status IN ('ready','failed')`
	HGMediaRemovedReferenceOwnerSQL = `SELECT owner_id,purpose FROM media_upload_sessions
	  WHERE asset_id=? AND status='deleted' FOR UPDATE`

	// 头像替换使用 users.user_id 唯一键先行串行化；有且只有本接口写入头像的归属关系。
	// 已有 file_name 保存裸文件名；新记录保存服务端对象键，沿用原列和唯一索引。
	HGUserAvatarLockSQL     = `SELECT id FROM users WHERE user_id=? FOR UPDATE`
	HGUserUploadedAvatarSQL = `SELECT file_name,storage_scope FROM user_avatar_uploads WHERE owner_id=? FOR UPDATE`
	HGUserAvatarSaveSQL     = `UPDATE users SET avatar_url=? WHERE id=?`
	HGUserAvatarInsertSQL   = `INSERT INTO user_avatar_uploads (owner_id,file_name,storage_scope) VALUES (?,?,?)`
	HGUserAvatarReplaceSQL  = `UPDATE user_avatar_uploads SET file_name=?,storage_scope=? WHERE owner_id=?`
	HGAvatarRetireQueueSQL  = `INSERT INTO media_removal_jobs
	  (source,resource_id,actor_id,storage_scope,object_key,phase,execute_after)
	  VALUES ('retired_avatar',?,?,?,?,'file',NOW(3))`
	// 按登记的文件定位唯一索引和上传者主键各点查一次；仍在用时不物理删除。
	HGAvatarRetiredInUseSQL = `SELECT EXISTS(SELECT 1 FROM user_avatar_uploads WHERE file_name=? LIMIT 1)
	  OR EXISTS(SELECT 1 FROM users WHERE user_id=? AND avatar_url IN (?,?) LIMIT 1)`
)
