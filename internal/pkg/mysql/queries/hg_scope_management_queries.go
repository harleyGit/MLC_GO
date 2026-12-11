package SQLQueriesPackage

// 管理列表按单类型、单状态读取 idx_iam_scope_business_page 倒序游标；每段最多一页加一条探测。
// 权威实体以各表主键复核同状态记录，排除旧占位和孤儿登记，不联查成员、绑定或商家明细。
const (
	hgManagedScopePageHead = `SELECT r.id,r.scope_id,r.scope_name FROM iam_scope_resources r
WHERE r.scope_type=? AND r.status=? AND r.business_verified=1 AND (`
	hgManagedScopeEntityExists = `
  (r.scope_type='creator' AND EXISTS (SELECT 1 FROM hg_creator_spaces b WHERE b.scope_id=r.scope_id AND b.status=r.status)) OR
  (r.scope_type='organization' AND EXISTS (SELECT 1 FROM hg_business_organizations b WHERE b.scope_id=r.scope_id AND b.status=r.status)) OR
  (r.scope_type='environment' AND EXISTS (SELECT 1 FROM hg_operation_environments b WHERE b.scope_id=r.scope_id AND b.status=r.status)) OR
  (r.scope_type='crawler_project' AND EXISTS (SELECT 1 FROM hg_crawler_projects b WHERE b.scope_id=r.scope_id AND b.status=r.status)) OR
  (r.scope_type='content_channel' AND EXISTS (SELECT 1 FROM hg_content_channels b WHERE b.scope_id=r.scope_id AND b.status=r.status)) OR
  (r.scope_type='region' AND EXISTS (SELECT 1 FROM hg_business_regions b WHERE b.scope_id=r.scope_id AND b.status=r.status))
)`
	HGSelectManagedBusinessScopesFirst = hgManagedScopePageHead + hgManagedScopeEntityExists + ` ORDER BY r.id DESC LIMIT ?`
	HGSelectManagedBusinessScopesAfter = hgManagedScopePageHead + hgManagedScopeEntityExists + ` AND r.id<? ORDER BY r.id DESC LIMIT ?`
)

// 编辑详情按 IAM 唯一键和业务主键点查，同一语句读取状态与业务元数据；不接受客户端指定表名。
const (
	hgBusinessScopeDetailFrom  = ` FROM iam_scope_resources r JOIN `
	hgBusinessScopeDetailWhere = ` b ON b.scope_id=r.scope_id AND b.status=r.status
WHERE r.scope_type=? AND r.scope_id=? AND r.business_verified=1 LIMIT 1`
	HGSelectCreatorScopeDetail      = `SELECT r.scope_name,r.status,b.owner_user_id,'',''` + hgBusinessScopeDetailFrom + `hg_creator_spaces` + hgBusinessScopeDetailWhere
	HGSelectOrganizationScopeDetail = `SELECT r.scope_name,r.status,'','',''` + hgBusinessScopeDetailFrom + `hg_business_organizations` + hgBusinessScopeDetailWhere
	HGSelectEnvironmentScopeDetail  = `SELECT r.scope_name,r.status,'',b.environment_code,''` + hgBusinessScopeDetailFrom + `hg_operation_environments` + hgBusinessScopeDetailWhere
	HGSelectProjectScopeDetail      = `SELECT r.scope_name,r.status,'','',COALESCE(b.organization_id,'')` + hgBusinessScopeDetailFrom + `hg_crawler_projects` + hgBusinessScopeDetailWhere
	HGSelectChannelScopeDetail      = `SELECT r.scope_name,r.status,'','',COALESCE(b.organization_id,'')` + hgBusinessScopeDetailFrom + `hg_content_channels` + hgBusinessScopeDetailWhere
	HGSelectRegionScopeDetail       = `SELECT r.scope_name,r.status,'',b.region_code,''` + hgBusinessScopeDetailFrom + `hg_business_regions` + hgBusinessScopeDetailWhere
)

// 重命名先锁同一 IAM 资源，再按业务主键更新一行；对原名作精确比较，不改状态、编码或归属。
const (
	HGSelectManagedScopeNameForUpdate = `SELECT r.scope_name,r.status FROM iam_scope_resources r
WHERE r.scope_type=? AND r.scope_id=? AND r.business_verified=1 AND (` + hgManagedScopeEntityExists + ` LIMIT 1 FOR UPDATE`
	HGRenameIAMBusinessScope   = `UPDATE iam_scope_resources SET scope_name=? WHERE scope_type=? AND scope_id=? AND status=1 AND business_verified=1`
	hgBusinessScopeRenameWhere = ` SET name=? WHERE scope_id=? AND status=1 AND CAST(name AS BINARY)=CAST(? AS BINARY)`
	HGRenameCreatorScope       = `UPDATE hg_creator_spaces` + hgBusinessScopeRenameWhere
	HGRenameOrganizationScope  = `UPDATE hg_business_organizations` + hgBusinessScopeRenameWhere
	HGRenameEnvironmentScope   = `UPDATE hg_operation_environments` + hgBusinessScopeRenameWhere
	HGRenameProjectScope       = `UPDATE hg_crawler_projects` + hgBusinessScopeRenameWhere
	HGRenameChannelScope       = `UPDATE hg_content_channels` + hgBusinessScopeRenameWhere
	HGRenameRegionScope        = `UPDATE hg_business_regions` + hgBusinessScopeRenameWhere
)
