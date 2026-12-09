package SQLQueriesPackage

// 按私有附件的二进制主键点查；已封存且撤销、直传授权已过期才允许回收。
// 关联按 idx_im_attachment_message 检查，不扫描消息 JSON、不修改历史消息和会话。
const (
	HGMediaLegacyIMCleanupLockSQL = `SELECT a.object_key,a.immutable_key FROM im_private_attachment a
	  WHERE a.id=? AND a.owner_id=? AND a.state='deleted' AND a.immutable_key<>'' AND a.lease_token IS NULL
	    AND a.upload_expires_at<=NOW(3) AND a.next_check_at<=NOW(3)
	    AND NOT EXISTS(SELECT 1 FROM im_message_attachment r WHERE r.attachment_id=a.id LIMIT 1) FOR UPDATE`
	HGMediaLegacyIMCleanupFinishSQL = `DELETE a FROM im_private_attachment a
	  WHERE a.id=? AND a.owner_id=? AND a.state='deleted' AND a.object_key=? AND a.immutable_key=?
	    AND NOT EXISTS(SELECT 1 FROM im_message_attachment r WHERE r.attachment_id=a.id LIMIT 1)`
)
