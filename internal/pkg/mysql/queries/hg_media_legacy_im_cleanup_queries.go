package SQLQueriesPackage

// 按私有附件二进制主键点查；只允许本人已封存且直传、审核权限都已结束的原件。
// 消息和关系表不跟随资产删除；读取仍需现有会话与附件状态校验。
const (
	hgMediaLegacyIMSettledSQL = ` AND state IN ('ready','deleted') AND immutable_key<>'' AND lease_token IS NULL
	  AND upload_expires_at<=NOW(3) AND next_check_at<=NOW(3)`
	HGMediaLegacyIMCleanupLockSQL = `SELECT object_key,immutable_key FROM im_private_attachment
	  WHERE id=? AND owner_id=?` + hgMediaLegacyIMSettledSQL + ` FOR UPDATE`
	HGMediaLegacyIMCleanupRemoveSQL = `DELETE FROM im_private_attachment
	  WHERE id=? AND owner_id=? AND object_key=? AND immutable_key=?` + hgMediaLegacyIMSettledSQL
)
