package SQLQueriesPackage

const (
	// 启用媒体模块前校验各表和必需增量字段；仅启动期执行，不扫描业务数据。
	HGMediaAssetSchemaSQL   = `SELECT asset_id,sealed_key FROM media_assets LIMIT 0`
	HGMediaSessionSchemaSQL = `SELECT upload_id,next_check_at,lease_token FROM media_upload_sessions LIMIT 0`
	HGMediaQuotaSchemaSQL   = `SELECT owner_id FROM media_upload_quota LIMIT 0`
	// HGMediaQuotaCreateSQL 为单用户申请串行化建立短事务锁，不扫描整张媒体表；按 owner 主键定位。
	HGMediaQuotaCreateSQL = `INSERT IGNORE INTO media_upload_quota (owner_id) VALUES (?)`
	HGMediaQuotaLockSQL   = `SELECT owner_id FROM media_upload_quota WHERE owner_id = ? FOR UPDATE`
	// HGMediaReservationSQL 由 owner/status/expires 索引过滤，最多 20 个活动会话；禁止按全表统计配额。
	HGMediaReservationSQL      = `SELECT expected_size FROM media_upload_sessions WHERE owner_id = ? AND status IN ('pending','processing') AND expires_at > NOW(3) LIMIT 21`
	HGMediaFindIdempotencySQL  = `SELECT upload_id, asset_id, purpose, mime_type, expected_size, expected_sha256, object_key, status, expires_at FROM media_upload_sessions WHERE owner_id = ? AND idempotency_key = ?`
	HGMediaInsertAssetSQL      = `INSERT INTO media_assets (asset_id, owner_id, purpose, bucket, object_key, mime_type, file_size, sha256, status, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'pending', NOW(3), NOW(3))`
	HGMediaInsertSessionSQL    = `INSERT INTO media_upload_sessions (upload_id, asset_id, owner_id, idempotency_key, purpose, mime_type, expected_size, expected_sha256, object_key, status, expires_at, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 'pending', DATE_ADD(NOW(3), INTERVAL 24 HOUR), NOW(3))`
	HGMediaLockSessionSQL      = `SELECT asset_id, owner_id, purpose, mime_type, expected_size, object_key, status, expires_at FROM media_upload_sessions WHERE upload_id = ? FOR UPDATE`
	HGMediaFindOwnedSessionSQL = `SELECT asset_id, object_key, expected_size, status, expires_at FROM media_upload_sessions WHERE upload_id = ? AND owner_id = ?`
	HGMediaProcessSessionSQL   = `UPDATE media_upload_sessions SET status = 'processing', completed_at = NOW(3), next_check_at = NOW(3) WHERE upload_id = ? AND status = 'pending'`
	HGMediaProcessAssetSQL     = `UPDATE media_assets SET status = 'processing', updated_at = NOW(3) WHERE asset_id = ? AND status = 'pending'`
	HGMediaOwnerAssetSQL       = `SELECT purpose, mime_type, file_size, status FROM media_assets WHERE asset_id = ? AND owner_id = ?`
	HGMediaOwnerDownloadSQL    = `SELECT purpose,status,sealed_key FROM media_assets WHERE asset_id=? AND owner_id=?`
	HGMediaDeleteSchemaSQL     = `SELECT job_id,finalized_at FROM media_delete_jobs LIMIT 0`
	HGMediaRefsSchemaSQL       = `SELECT ref_id FROM media_asset_refs LIMIT 0`
	// 审核由 (status,next_check_at,upload_id) 索引驱动；单行 SKIP LOCKED，外部 I/O 发生在租约事务提交后。
	HGMediaReviewClaimSQL  = `SELECT upload_id,asset_id,purpose,object_key,mime_type,expected_size,expected_sha256,attempts FROM media_upload_sessions WHERE status='processing' AND next_check_at<=NOW(3) AND expires_at>NOW(3) ORDER BY next_check_at,upload_id LIMIT 1 FOR UPDATE SKIP LOCKED`
	HGMediaReviewLeaseSQL  = `UPDATE media_upload_sessions SET lease_token=?, attempts=attempts+1, next_check_at=DATE_ADD(NOW(3), INTERVAL 330 SECOND) WHERE upload_id=? AND status='processing'`
	HGMediaReviewLockSQL   = `SELECT status,lease_token FROM media_upload_sessions WHERE upload_id=? FOR UPDATE`
	HGMediaReviewFinishSQL = `UPDATE media_upload_sessions SET status=?,lease_token=NULL,next_check_at=DATE_ADD(NOW(3), INTERVAL ? SECOND) WHERE upload_id=? AND status='processing' AND lease_token=?`
	HGMediaReviewAssetSQL  = `UPDATE media_assets SET status=?,sealed_key=?,width=?,height=?,duration_ms=?,updated_at=NOW(3) WHERE asset_id=? AND status='processing'`
	// 过期检查仅使用 (status,expires_at,upload_id) 索引，单次只锁一个会话；不得在事务内删除 S3 对象。
	HGMediaExpireClaimSQL      = `SELECT upload_id,asset_id,object_key,status FROM media_upload_sessions WHERE status='pending' AND expires_at<=NOW(3) AND (lease_token IS NULL OR next_check_at<=NOW(3)) ORDER BY expires_at,upload_id LIMIT 1 FOR UPDATE SKIP LOCKED`
	HGMediaExpireProcessingSQL = `SELECT upload_id,asset_id,object_key,status FROM media_upload_sessions WHERE status='processing' AND expires_at<=NOW(3) AND (lease_token IS NULL OR next_check_at<=NOW(3)) ORDER BY expires_at,upload_id LIMIT 1 FOR UPDATE SKIP LOCKED`
	// 预约通过任务复合唯一键反查；候选仍按 (status,expires_at,upload_id) 顺序，避免待删头部反复被领取。
	hgMediaExpireExceptRemovalSQL = ` AND NOT EXISTS(SELECT 1 FROM media_removal_jobs j
	  WHERE j.source='new' AND j.resource_id=media_upload_sessions.asset_id AND j.phase='record')`
	HGMediaExpireFailedSQL    = `SELECT upload_id,asset_id,object_key,status FROM media_upload_sessions WHERE status='failed' AND expires_at<=NOW(3) AND (lease_token IS NULL OR next_check_at<=NOW(3))` + hgMediaExpireExceptRemovalSQL + ` ORDER BY expires_at,upload_id LIMIT 1 FOR UPDATE SKIP LOCKED`
	HGMediaExpireReadySQL     = `SELECT upload_id,asset_id,object_key,status FROM media_upload_sessions WHERE status='ready' AND expires_at<=NOW(3) AND (lease_token IS NULL OR next_check_at<=NOW(3))` + hgMediaExpireExceptRemovalSQL + ` ORDER BY expires_at,upload_id LIMIT 1 FOR UPDATE SKIP LOCKED`
	HGMediaExpireAssetLockSQL = `SELECT status,sealed_key FROM media_assets WHERE asset_id=? FOR UPDATE`
	HGMediaHasRefSQL          = `SELECT 1 FROM media_asset_refs WHERE asset_id=? LIMIT 1`
	HGMediaExpireAttachSQL    = `UPDATE media_upload_sessions SET status='attached',lease_token=NULL WHERE upload_id=? AND status='ready'`
	HGMediaExpireAssetSQL     = `UPDATE media_assets SET status='deleting',updated_at=NOW(3) WHERE asset_id=? AND status IN ('pending','processing','failed','ready')`
	HGMediaExpireSessionSQL   = `UPDATE media_upload_sessions SET status='deleting',lease_token=NULL WHERE upload_id=? AND status IN ('pending','processing','failed','ready')`
	HGMediaDeleteQueueSQL     = `INSERT INTO media_delete_jobs (asset_id,bucket,object_key,execute_after,updated_at) VALUES (?,?,?,NOW(3),NOW(3))`
	// 删除任务由 (status,execute_after,job_id) 索引驱动；租约提交后才允许对象存储 I/O。
	HGMediaDeleteClaimSQL        = `SELECT job_id,asset_id,bucket,object_key,attempts FROM media_delete_jobs WHERE status='pending' AND execute_after<=NOW(3) ORDER BY execute_after,job_id LIMIT 1 FOR UPDATE SKIP LOCKED`
	HGMediaDeleteReclaimSQL      = `SELECT job_id,asset_id,bucket,object_key,attempts FROM media_delete_jobs WHERE status='leased' AND execute_after<=NOW(3) ORDER BY execute_after,job_id LIMIT 1 FOR UPDATE SKIP LOCKED`
	HGMediaDeleteLeaseSQL        = `UPDATE media_delete_jobs SET status='leased',lease_token=?,attempts=attempts+1,execute_after=DATE_ADD(NOW(3),INTERVAL 120 SECOND),updated_at=NOW(3) WHERE job_id=? AND status IN ('pending','leased')`
	HGMediaDeleteFinishSQL       = `UPDATE media_delete_jobs SET status=?,lease_token=NULL,execute_after=DATE_ADD(NOW(3),INTERVAL ? SECOND),updated_at=NOW(3) WHERE job_id=? AND status='leased' AND lease_token=?`
	HGMediaDeleteRemainingSQL    = `SELECT 1 FROM media_delete_jobs WHERE asset_id=? AND status<>'done' LIMIT 1`
	HGMediaDeleteFinalAssetSQL   = `UPDATE media_assets SET status='deleted',updated_at=NOW(3) WHERE asset_id=? AND status='deleting'`
	HGMediaDeleteFinalSessionSQL = `UPDATE media_upload_sessions SET status='deleted' WHERE asset_id=? AND status='deleting'`
	// (status,finalized_at,job_id) 游标只访问未核对的已删任务，不在亿级资源表上轮询。
	HGMediaDeleteRecoverSQL          = `SELECT job_id,asset_id FROM media_delete_jobs WHERE status='done' AND finalized_at IS NULL ORDER BY job_id LIMIT 1`
	HGMediaMarkFinalizedSQL          = `UPDATE media_delete_jobs SET finalized_at=NOW(3) WHERE asset_id=? AND status='done' AND finalized_at IS NULL`
	HGMediaMarkDeleteJobFinalizedSQL = `UPDATE media_delete_jobs SET finalized_at=NOW(3) WHERE job_id=? AND status='done' AND finalized_at IS NULL`
	// 业务服务须先锁定/核实业务主表；以下只借助 (biz_type,biz_id,slot) 唯一键锁定单个业务槽。
	HGMediaReferenceSlotSQL    = `SELECT asset_id FROM media_asset_refs WHERE biz_type=? AND biz_id=? AND slot=? FOR UPDATE`
	HGMediaReferenceSessionSQL = `SELECT status FROM media_upload_sessions WHERE asset_id=? FOR UPDATE`
	HGMediaReferenceAssetSQL   = `SELECT owner_id,purpose,status FROM media_assets WHERE asset_id=? FOR UPDATE`
	HGMediaReferenceInsertSQL  = `INSERT INTO media_asset_refs (asset_id,owner_id,biz_type,biz_id,slot,created_at) VALUES (?,?,?,?,?,NOW(3))`
	HGMediaReferenceUpdateSQL  = `UPDATE media_asset_refs SET asset_id=?,owner_id=? WHERE biz_type=? AND biz_id=? AND slot=? AND asset_id=?`
	HGMediaReferenceDeleteSQL  = `DELETE FROM media_asset_refs WHERE biz_type=? AND biz_id=? AND slot=? AND asset_id=?`
	HGMediaReferenceAttachSQL  = `UPDATE media_upload_sessions SET status='attached' WHERE asset_id=? AND status IN ('ready','attached')`
	// 解绑后保留 24 小时保护期；只有在最后一个引用消失后才使会话重新参与有界过期回收。
	HGMediaReferenceReleaseSQL = `UPDATE media_upload_sessions SET status='ready',expires_at=DATE_ADD(NOW(3),INTERVAL 24 HOUR) WHERE asset_id=? AND status='attached'`
	// 仅供显式 opt-in 的独占 debug 测试使用：未清空新媒体表时拒绝运行全局 worker 验收。
	HGMediaDebugEmptySQL          = `SELECT EXISTS(SELECT 1 FROM media_assets LIMIT 1)+EXISTS(SELECT 1 FROM media_delete_jobs LIMIT 1)`
	HGMediaDebugExpireSQL         = `UPDATE media_upload_sessions SET expires_at=DATE_SUB(NOW(3),INTERVAL 1 SECOND) WHERE upload_id=? AND asset_id=? AND owner_id=? AND status='ready'`
	HGMediaDebugAssetStatusSQL    = `SELECT status FROM media_assets WHERE asset_id=? AND owner_id=?`
	HGMediaDebugInspectSQL        = `SELECT asset_id,owner_id,status,object_key FROM media_assets ORDER BY asset_id LIMIT 2`
	HGMediaDebugInspectSessionSQL = `SELECT upload_id,status FROM media_upload_sessions WHERE asset_id=? LIMIT 2`
	// 仅清理经人工检查为单条新测试记录的夹具；必须先由正常 worker 标记已删除且两个 S3 Key 不存在。
	HGMediaDebugExpirePendingSQL = `UPDATE media_upload_sessions SET expires_at=DATE_SUB(NOW(3),INTERVAL 1 SECOND) WHERE upload_id=? AND asset_id=? AND owner_id=? AND status='pending'`
	HGMediaDebugDoneJobsSQL      = `SELECT COUNT(*) FROM media_delete_jobs WHERE asset_id=? AND status='done'`
	HGMediaDebugDeleteJobsSQL    = `DELETE FROM media_delete_jobs WHERE asset_id=? AND status='done'`
	HGMediaDebugDeleteSessionSQL = `DELETE FROM media_upload_sessions WHERE upload_id=? AND asset_id=? AND owner_id=? AND status='deleted'`
	HGMediaDebugDeleteAssetSQL   = `DELETE FROM media_assets WHERE asset_id=? AND owner_id=? AND status='deleted'`
	HGMediaDebugDeleteQuotaSQL   = `DELETE FROM media_upload_quota WHERE owner_id=?`
	// 旧来源只读样本：均走主键顺序，100 行上限，不按未索引的 URL/路径过滤，不读取文件字节或输出隐私。
	HGMediaLegacyAvatarSampleSQL = `SELECT user_id,avatar_url FROM users ORDER BY id LIMIT 100`
	HGMediaLegacyMallSampleSQL   = `SELECT user_id,product_id,storage_key,status FROM mall_product_image ORDER BY id LIMIT 100`
	HGMediaLegacyVideoSampleSQL  = `SELECT user_id,submission_id,file_path,upload_status FROM video_files ORDER BY id LIMIT 100`
	HGMediaLegacyIMSampleSQL     = `SELECT owner_id,conversation_id,object_key,immutable_key,state FROM im_private_attachment ORDER BY id LIMIT 100`
	// 盘点按固定来源顺序和各自主键倒序推进，每次 LIMIT 由服务端限制 <= 51；不扫描对象内容或返回 owner/key/URL。
	// 新媒体无类别走 PRIMARY(asset_id)，按种类走 idx_media_inventory_kind(media_kind,asset_id)；迁移 000073 未执行时失败关闭。
	hgMediaInventoryColumnsSQL      = `SELECT asset_id,purpose,mime_type,file_size,status,(owner_id=?),` + hgMediaUndoUntilColumnSQL + ` FROM media_assets`
	HGMediaInventoryNewAllFirstSQL  = hgMediaInventoryColumnsSQL + ` ORDER BY asset_id DESC LIMIT ?`
	HGMediaInventoryNewAllSQL       = hgMediaInventoryColumnsSQL + ` WHERE asset_id<? ORDER BY asset_id DESC LIMIT ?`
	HGMediaInventoryNewKindFirstSQL = hgMediaInventoryColumnsSQL + ` WHERE media_kind=? ORDER BY asset_id DESC LIMIT ?`
	HGMediaInventoryNewKindSQL      = hgMediaInventoryColumnsSQL + ` WHERE media_kind=? AND asset_id<? ORDER BY asset_id DESC LIMIT ?`
	// 场景单选与场景+种类分别走 000104 的复合索引，等值前缀后再按 asset_id 限界倒序。
	// 索引未部署时报错，不退化为扫描媒体表后过滤；未按场景筛选的旧请求不依赖新增索引。
	hgMediaInventoryPurposeSQL          = hgMediaInventoryColumnsSQL + ` FORCE INDEX (idx_media_inventory_purpose) WHERE purpose=?`
	hgMediaInventoryPurposeKindSQL      = hgMediaInventoryColumnsSQL + ` FORCE INDEX (idx_media_inventory_purpose_kind) WHERE purpose=? AND media_kind=?`
	HGMediaInventoryPurposeFirstSQL     = hgMediaInventoryPurposeSQL + ` ORDER BY asset_id DESC LIMIT ?`
	HGMediaInventoryPurposeNextSQL      = hgMediaInventoryPurposeSQL + ` AND asset_id<? ORDER BY asset_id DESC LIMIT ?`
	HGMediaInventoryPurposeKindFirstSQL = hgMediaInventoryPurposeKindSQL + ` ORDER BY asset_id DESC LIMIT ?`
	HGMediaInventoryPurposeKindNextSQL  = hgMediaInventoryPurposeKindSQL + ` AND asset_id<? ORDER BY asset_id DESC LIMIT ?`
	// 旧商品与视频均按 PRIMARY(id) 游标；视频源只对应 video 类型，商品图片只对应 image。
	HGMediaInventoryMallFirstSQL  = `SELECT id,status FROM mall_product_image ORDER BY id DESC LIMIT ?`
	HGMediaInventoryMallSQL       = `SELECT id,status FROM mall_product_image WHERE id<? ORDER BY id DESC LIMIT ?`
	HGMediaInventoryVideoFirstSQL = `SELECT id,mime_type,file_size,upload_status FROM video_files ORDER BY id DESC LIMIT ?`
	HGMediaInventoryVideoSQL      = `SELECT id,mime_type,file_size,upload_status FROM video_files WHERE id<? ORDER BY id DESC LIMIT ?`
	// 旧头像沿 idx_users_avatar_inventory(hg_has_avatar,id) 倒序限界，最多回表读取 51 行。
	// 仅本人当前头像提供 URL 给服务层提取文件名；空操作者与其他用户均投影为 NULL。
	hgMediaInventoryAvatarBaseSQL = `SELECT id,CASE WHEN user_id=NULLIF(?, '') THEN avatar_url END AS owned_avatar_url
	  FROM users FORCE INDEX (idx_users_avatar_inventory) WHERE hg_has_avatar=1`
	HGMediaInventoryAvatarFirstSQL = hgMediaInventoryAvatarBaseSQL + ` ORDER BY id DESC LIMIT ?`
	HGMediaInventoryAvatarSQL      = hgMediaInventoryAvatarBaseSQL + ` AND id<? ORDER BY id DESC LIMIT ?`
	// 点开头像预览后按 users 主键读取当前引用，最多一行；列表不做逐行点查。
	HGMediaAdminAvatarRefSQL = `SELECT avatar_url FROM users WHERE id=? AND hg_has_avatar=1 LIMIT 1`
	// 商城两张图片资产表分别走 PRIMARY(id) 的有界倒序游标，无需联查 SKU、类目或交易，也不读取展示 URL。
	HGMediaInventoryCommerceFirstSQL = `SELECT id,status FROM commerce_media ORDER BY id DESC LIMIT ?`
	HGMediaInventoryCommerceSQL      = `SELECT id,status FROM commerce_media WHERE id<? ORDER BY id DESC LIMIT ?`
	HGMediaInventoryCategoryFirstSQL = `SELECT id,status FROM commerce_category_media ORDER BY id DESC LIMIT ?`
	HGMediaInventoryCategorySQL      = `SELECT id,status FROM commerce_category_media WHERE id<? ORDER BY id DESC LIMIT ?`
	// 旧私有 IM 仅返回类别/声明 MIME/大小/审核状态；无类别走 PRIMARY(id)，按类别走 idx_im_inventory_type。
	HGMediaInventoryIMAllFirstSQL  = `SELECT HEX(id),media_type,mime_type,byte_size,state FROM im_private_attachment ORDER BY id DESC LIMIT ?`
	HGMediaInventoryIMAllSQL       = `SELECT HEX(id),media_type,mime_type,byte_size,state FROM im_private_attachment WHERE id<UNHEX(?) ORDER BY id DESC LIMIT ?`
	HGMediaInventoryIMKindFirstSQL = `SELECT HEX(id),media_type,mime_type,byte_size,state FROM im_private_attachment WHERE media_type=? ORDER BY id DESC LIMIT ?`
	HGMediaInventoryIMKindSQL      = `SELECT HEX(id),media_type,mime_type,byte_size,state FROM im_private_attachment WHERE media_type=? AND id<UNHEX(?) ORDER BY id DESC LIMIT ?`

	// 操作只点查新媒体主键，按唯一 asset_id 找会话，按 idx_media_ref_asset 判是否存在引用；不从列表暴露归属。
	HGMediaAdminPreviewSQL = `SELECT a.owner_id,a.purpose,a.mime_type,a.status,a.bucket,a.sealed_key,
	  u.status,EXISTS(SELECT 1 FROM media_asset_refs r WHERE r.asset_id=a.asset_id LIMIT 1)
	  FROM media_assets a JOIN media_upload_sessions u
	    ON u.asset_id=a.asset_id AND u.owner_id=a.owner_id AND u.purpose=a.purpose AND u.object_key=a.object_key
	  WHERE a.asset_id=?`
	// 删除与审核、引用和过期清理同为会话→资源的锁顺序；只锁唯一键，按声明 MIME 核对附件用途，不在事务中访问存储。
	HGMediaAdminDeleteSessionSQL = `SELECT upload_id,owner_id,purpose,mime_type,object_key,status,
	  (expires_at>DATE_ADD(created_at,INTERVAL 24 HOUR) AND expires_at>NOW(3))
	  FROM media_upload_sessions WHERE asset_id=? FOR UPDATE`
	HGMediaAdminDeleteAssetSQL = `SELECT owner_id,purpose,mime_type,object_key,bucket,status,sealed_key FROM media_assets WHERE asset_id=? FOR UPDATE`
	// 旧管理删除的测试和对照 SQL；新提交只走 HGMediaRemovalScheduleSQL，不立即改变资源状态。
	HGMediaAdminDeleteQueueSQL = `INSERT INTO media_delete_jobs (asset_id,bucket,object_key,execute_after,updated_at)
	  VALUES (?,?,?,DATE_ADD(NOW(3),INTERVAL 15 MINUTE),NOW(3)),(?,?,?,DATE_ADD(NOW(3),INTERVAL 15 MINUTE),NOW(3))`
	// 管理申请与任务同事务落审计；通过 idx_iam_audit_target_time 点查单资源，旧申请与自动过期不含硬删除意图。
	hgMediaLastDeleteAuditSQL     = ` FROM iam_audit_logs WHERE target_type='media_asset' AND target_id=`
	hgMediaLastDeleteOrderSQL     = ` AND action IN ('media.asset.delete','media.asset.delete.undo') ORDER BY created_at DESC,id DESC LIMIT 1`
	HGMediaAdminPurgeRequestedSQL = `SELECT COALESCE((SELECT action='media.asset.delete' AND JSON_CONTAINS(detail,'{"purge_asset":true}')` +
		hgMediaLastDeleteAuditSQL + `?` + hgMediaLastDeleteOrderSQL + `),0)`
	// 仅对有管理删除历史的资源补删；不把自动过期记录改成硬删除。
	HGMediaAdminDeleteHistorySQL = `SELECT COALESCE((SELECT action='media.asset.delete'` +
		hgMediaLastDeleteAuditSQL + `?` + hgMediaLastDeleteOrderSQL + `),0)`
	HGMediaAdminUndoStateSQL = `SELECT (SELECT IF(action='media.asset.delete',JSON_UNQUOTE(JSON_EXTRACT(detail,'$.previous_status')),NULL)` +
		hgMediaLastDeleteAuditSQL + `?` + hgMediaLastDeleteOrderSQL + `)`
	// 每次只点查单资源的两件任务；盘点仅对 deleting 行求值，不对每行单独发请求。
	hgMediaUndoDeadlineSQL = `SELECT IF(COUNT(*)=2,CAST(UNIX_TIMESTAMP(MIN(j.execute_after))*1000 AS UNSIGNED),NULL)
	  FROM media_delete_jobs j WHERE j.status='pending' AND j.attempts=0 AND j.execute_after>NOW(3) AND j.asset_id=`
	hgMediaUndoUntilColumnSQL = `CASE WHEN media_assets.status='deleting' AND
	  (SELECT action='media.asset.delete' AND JSON_UNQUOTE(JSON_EXTRACT(detail,'$.previous_status')) IN ('ready','failed')` +
		hgMediaLastDeleteAuditSQL + `media_assets.asset_id` + hgMediaLastDeleteOrderSQL + `)
	  THEN (` + hgMediaUndoDeadlineSQL + `media_assets.asset_id) END`
	HGMediaAdminUndoDeadlineSQL = `SELECT ` + hgMediaUndoUntilColumnSQL + ` FROM media_assets WHERE asset_id=?`
	// 先锁资源，再按唯一对象键锁两件任务；当前租约或任何重试都禁止撤销。
	HGMediaAdminUndoLockJobsSQL = `SELECT job_id FROM media_delete_jobs
	  WHERE bucket=? AND object_key IN (?,?) AND asset_id=? AND status='pending' AND attempts=0
	  ORDER BY job_id FOR UPDATE`
	// 持有两件任务的锁后重新按数据库时间判断；使用截止时间作为请求版本，拒绝过期页面撤销新的删除申请。
	HGMediaAdminUndoDeleteJobsSQL = `DELETE FROM media_delete_jobs WHERE job_id IN (?,?) AND asset_id=?
	  AND status='pending' AND attempts=0 AND execute_after>NOW(3)
	  AND CAST(UNIX_TIMESTAMP(execute_after)*1000 AS UNSIGNED)=?`
	HGMediaAdminUndoAssetSQL   = `UPDATE media_assets SET status=?,updated_at=NOW(3) WHERE asset_id=? AND status='deleting'`
	HGMediaAdminUndoSessionSQL = `UPDATE media_upload_sessions SET status=? WHERE asset_id=? AND status='deleting'`
	// 通过 uk_media_delete_object 核对当前桶内的两件已成功任务，再按资源主键硬删除；引用保护走 idx_media_ref_asset。
	HGMediaAdminPurgeDoneObjectsSQL = `SELECT COUNT(*) FROM media_delete_jobs WHERE asset_id=? AND bucket=? AND object_key IN (?,?) AND status='done'`
	HGMediaAdminPurgeAssetSQL       = `DELETE FROM media_assets WHERE asset_id=? AND status=?
	  AND NOT EXISTS(SELECT 1 FROM media_asset_refs WHERE asset_id=? LIMIT 1)`
)
