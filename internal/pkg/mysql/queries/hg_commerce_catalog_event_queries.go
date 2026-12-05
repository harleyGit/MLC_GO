package SQLQueriesPackage

const (
	// 商品锁串行化在线写和异步投影。在同一事务用主键更新有界聚合水位。
	HGCommerceProjectionLockSQL = `SELECT version,published_version FROM commerce_product WHERE product_id=? FOR UPDATE`
	HGCommerceInboxReadSQL      = `SELECT last_version,event_id FROM commerce_catalog_inbox WHERE product_id=?`
	HGCommerceInboxWriteSQL     = `INSERT INTO commerce_catalog_inbox(product_id,last_version,event_id) VALUES(?,?,?) AS new_event
		ON DUPLICATE KEY UPDATE event_id=IF(commerce_catalog_inbox.last_version<new_event.last_version,new_event.event_id,commerce_catalog_inbox.event_id),
		last_version=GREATEST(commerce_catalog_inbox.last_version,new_event.last_version)`
	HGCommerceBanAuditSQL = `INSERT INTO commerce_product_ban(product_id,actor_user_id,reason) VALUES(?,?,?)`
)
