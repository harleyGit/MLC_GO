package SQLQueriesPackage

// 权限目录按主键倒序游标分页。角色关联使用 idx_iam_rp_permission，绑定子集使用外键生成的 permission_id 索引。
const (
	hgIAMCatalogColumns = `p.id,p.permission_code,p.description,p.example_text,p.catalog_managed,p.catalog_version`
	hgIAMCatalogUsage   = `,p.catalog_managed=1 AND (EXISTS(SELECT 1 FROM iam_role_permissions rp WHERE rp.permission_id=p.id) OR EXISTS(SELECT 1 FROM iam_binding_allowed_permissions bp WHERE bp.permission_id=p.id))`
	hgIAMCatalogRead    = `SELECT ` + hgIAMCatalogColumns + hgIAMCatalogUsage + ` FROM iam_permissions p`
	hgIAMCatalogFuzzy   = `(p.permission_code LIKE ? ESCAPE '!' OR p.description LIKE ? ESCAPE '!' OR p.example_text LIKE ? ESCAPE '!')`

	HGSelectIAMCatalogFirst = hgIAMCatalogRead + ` ORDER BY p.id DESC LIMIT ?`
	HGSelectIAMCatalogAfter = hgIAMCatalogRead + ` WHERE p.id<? ORDER BY p.id DESC LIMIT ?`
	// 前置通配符不能命中编码索引。仅用于有容量上限的小型目录，且请求带超时；不复用到大表。
	HGSearchIAMCatalogFirst = hgIAMCatalogRead + ` WHERE ` + hgIAMCatalogFuzzy + ` ORDER BY p.id DESC LIMIT ?`
	HGSearchIAMCatalogAfter = hgIAMCatalogRead + ` WHERE p.id<? AND ` + hgIAMCatalogFuzzy + ` ORDER BY p.id DESC LIMIT ?`
	HGSelectIAMCatalogItem  = hgIAMCatalogRead + ` WHERE p.id=?`
	HGLockIAMCatalogItem    = hgIAMCatalogRead + ` WHERE p.id=? FOR UPDATE`

	// 创建前锁定单例行串行核对兼容上限，不更新授权策略版本；计数最多扫描上限条主键。
	HGLockIAMCatalogCapacity   = `SELECT revision FROM iam_policy_revision WHERE id=1 FOR UPDATE`
	HGCountIAMCatalogUpToLimit = `SELECT COUNT(*) FROM (SELECT id FROM iam_permissions ORDER BY id LIMIT ?) AS bounded_catalog`
	HGInsertIAMCatalogItem     = `INSERT INTO iam_permissions(permission_code,description,example_text,catalog_managed) VALUES(?,?,?,1)`
	HGUpdateIAMCatalogItem     = `UPDATE iam_permissions SET description=?,example_text=?,catalog_version=catalog_version+1 WHERE id=? AND catalog_version=?`
	// 仅删除后台创建的单条记录；两个权限外键禁止删除被引用项，包括并发新增的引用。
	HGDeleteIAMCatalogItem = `DELETE FROM iam_permissions WHERE id=? AND catalog_managed=1 AND catalog_version=?`
)
