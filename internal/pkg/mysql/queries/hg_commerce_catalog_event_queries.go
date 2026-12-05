package SQLQueriesPackage

const (
	// 商品锁串行化在线写和异步投影。在同一事务用主键更新有界聚合水位。
	HGCommerceProjectionLockSQL = `SELECT version,published_version FROM commerce_product WHERE product_id=? FOR UPDATE`
	HGCommerceInboxReadSQL      = `SELECT last_version,event_id FROM commerce_catalog_inbox WHERE product_id=?`
	HGCommerceInboxWriteSQL     = `INSERT INTO commerce_catalog_inbox(product_id,last_version,event_id) VALUES(?,?,?) AS new_event
		ON DUPLICATE KEY UPDATE event_id=IF(commerce_catalog_inbox.last_version<new_event.last_version,new_event.event_id,commerce_catalog_inbox.event_id),
		last_version=GREATEST(commerce_catalog_inbox.last_version,new_event.last_version)`
	// 治理键使用与商品 ID 不相交的 g: 命名空间；审计主键精确验证同事务事实，单语句更新版本水位。
	HGCommerceGovernanceInboxWriteSQL = `INSERT INTO commerce_catalog_inbox(product_id,last_version,event_id)
		SELECT incoming.inbox_key,incoming.audit_version,incoming.envelope_id FROM (
		  SELECT CONVERT(? USING ascii) COLLATE ascii_bin inbox_key,a.id audit_version,CONVERT(? USING ascii) COLLATE ascii_bin envelope_id FROM iam_audit_logs a
		  WHERE a.id=? AND a.action=? AND a.target_type=? AND CAST(a.target_id AS BINARY)=CAST(? AS BINARY)
		) incoming
		ON DUPLICATE KEY UPDATE event_id=IF(last_version<incoming.audit_version,incoming.envelope_id,commerce_catalog_inbox.event_id),
			last_version=GREATEST(last_version,incoming.audit_version)`
	HGCommerceGovernanceAuditExistsSQL = `SELECT EXISTS(SELECT 1 FROM iam_audit_logs WHERE id=? AND action=? AND target_type=?
		AND CAST(target_id AS BINARY)=CAST(? AS BINARY))`
	HGCommerceBanAuditSQL = `INSERT INTO commerce_product_ban(product_id,actor_user_id,reason) VALUES(?,?,?)`
)
