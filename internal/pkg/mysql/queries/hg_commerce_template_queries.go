package SQLQueriesPackage

// 主键锁类目写，避免编辑模板与类目停用交叉。版本点查走主键，最新发布走专用复合索引。
const (
	hgCommercePublishedPhysicalSource = ` AND t.product_type='PHYSICAL' AND t.effective_hash IS NULL AND t.published=1`
	HGCommerceTemplateLeafSQL         = `SELECT c.id FROM commerce_category c WHERE c.id=? AND ` + hgCommerceCategoryLeafCheck
	HGCommerceTemplateCurrentSQL      = `SELECT version,published,attributes,rules,effective_hash FROM commerce_category_template
		WHERE category_id=? AND product_type=? AND effective_hash IS NULL AND published=1 ORDER BY version DESC LIMIT 1`
	HGCommerceTemplateVersionSQL = `SELECT version,published,attributes,rules,effective_hash FROM commerce_category_template
		WHERE category_id=? AND product_type=? AND version=? AND published=1`
	// 运维草稿及合成快照使用同一类目行锁分配版本；主键前缀读取最大版本。
	HGCommerceTemplateMaxVersionSQL = `SELECT COALESCE(MAX(version),0) FROM commerce_category_template WHERE category_id=? AND product_type=?`
	// 发布时间区分更换类目 ID 后重建的同版本模板；最新点查走发布版本索引，最多回表一行。
	HGCommerceTemplatePointerSQL = `SELECT version,published_at FROM commerce_category_template
		WHERE category_id=? AND product_type=? AND effective_hash IS NULL AND published=1 ORDER BY version DESC LIMIT 1`
	HGCommerceTemplatePinnedPointerSQL = `SELECT version,published_at FROM commerce_category_template
		WHERE category_id=? AND product_type=? AND version=? AND published=1`
	HGCommerceTemplateCachePayloadSQL = `SELECT attributes,rules,effective_hash FROM commerce_category_template
		WHERE category_id=? AND product_type=? AND version=? AND published=1 AND published_at=?`
	HGCommerceTemplateLatestSQL = `SELECT version,published,attributes,rules,effective_hash,draft_revision FROM commerce_category_template
		WHERE category_id=? AND product_type=? AND effective_hash IS NULL ORDER BY version DESC LIMIT 1`
	HGCommerceTemplateAdminVersionSQL = `SELECT version,published,attributes,rules,effective_hash,draft_revision FROM commerce_category_template
		WHERE category_id=? AND product_type=? AND version=?`
	// 恢复仅从同类目、商品类型下的运营版本复制，不接受商品继承合成快照。
	HGCommerceTemplateRestoreSourceSQL = `SELECT version FROM commerce_category_template
		WHERE category_id=? AND product_type=? AND version=? AND effective_hash IS NULL`
	HGCommerceTemplateCategorySQL     = `SELECT id FROM commerce_category WHERE id=? AND status=1`
	HGCommerceTemplateCategoryLockSQL = HGCommerceTemplateCategorySQL + ` FOR UPDATE`
	HGCommerceTemplateOtherTypeSQL    = `SELECT EXISTS(SELECT 1 FROM commerce_category_template
		WHERE category_id=? AND product_type='MEMBERSHIP_CARD' AND effective_hash IS NULL AND published=1 LIMIT 1)`
	HGCommerceTemplateSaveSQL         = `INSERT INTO commerce_category_template(category_id,product_type,version,attributes,created_by) VALUES(?,?,?,?,?)`
	HGCommerceTemplateCompiledSaveSQL = `INSERT INTO commerce_category_template(category_id,product_type,version,attributes,created_by,rules) VALUES(?,?,?,?,?,?)`
	// 工作台在同一类目锁中写一个待发布版本；更新同时匹配主键、未发布状态与读取的修订号。
	HGCommerceTemplateDraftInsertSQL = `INSERT INTO commerce_category_template(category_id,product_type,version,attributes,created_by,rules,draft_revision)
		VALUES(?,?,?,?,?,?,1)`
	HGCommerceTemplateDraftUpdateSQL = `UPDATE commerce_category_template SET attributes=?,rules=?,draft_revision=draft_revision+1
		WHERE category_id=? AND product_type=? AND version=? AND published=0 AND effective_hash IS NULL AND draft_revision=?`
	// 同类目行锁内按唯一指纹复用，不生成每个商品一份模板。
	HGCommerceEffectiveTemplateVersionSQL = `SELECT version FROM commerce_category_template WHERE category_id=? AND product_type=? AND effective_hash=? AND published=1`
	HGCommerceEffectiveTemplateSaveSQL    = `INSERT INTO commerce_category_template
		(category_id,product_type,version,published,attributes,created_by,published_at,rules,effective_hash)
		VALUES(?,?,?,1,?,'system-template-inheritance',UTC_TIMESTAMP(3),?,?)`
	HGCommerceTemplatePublishSQL = `UPDATE commerce_category_template SET published=1,published_at=UTC_TIMESTAMP(3)
		WHERE category_id=? AND product_type=? AND version=? AND published=0`
	HGCommerceTemplatePublishAdminSQL = `UPDATE commerce_category_template SET published=1,published_at=UTC_TIMESTAMP(3),published_by=?
		WHERE category_id=? AND product_type=? AND version=? AND effective_hash IS NULL AND published=0`
	HGCommerceTemplateHistorySQL = `SELECT version,published,created_at,published_at FROM commerce_category_template
		WHERE category_id=? AND product_type=? AND effective_hash IS NULL AND version<? ORDER BY version DESC LIMIT 21`
	// 主键回升而非扫描子树：同类型至多五个节点，每节点通过 idx_commerce_template_source 读取一个已发布源模板。
	hgCommerceTemplatePath = `WITH RECURSIVE path AS (
		SELECT id,parent_id,depth FROM commerce_category WHERE id=? AND status=1
		UNION ALL SELECT p.id,p.parent_id,p.depth FROM path t JOIN commerce_category p
		ON p.id=t.parent_id AND p.depth=t.depth-1 AND p.status=1 WHERE t.depth>1)`
	// 工作台只读当前类目及至多五级祖先，避免加载整棵类目树。
	HGCommerceTemplateEditorPathSQL = hgCommerceTemplatePath + `
		SELECT c.id,c.name FROM path p JOIN commerce_category c ON c.id=p.id ORDER BY p.depth`
	HGCommerceTemplateLayersSQL = hgCommerceTemplatePath + `
		SELECT t.id,v.version,v.attributes,v.rules FROM path t
		JOIN LATERAL (SELECT version,attributes,rules FROM commerce_category_template
			WHERE category_id=t.id AND product_type=? AND effective_hash IS NULL AND published=1
			ORDER BY version DESC LIMIT 1) v ON TRUE
		WHERE (? OR t.id<>?) ORDER BY t.depth`
	// 最多 40 个库主键；每个字典最多 50 个选项，窗口汇总固定标准值顺序。
	HGCommerceTemplateLibrarySQL = `SELECT a.attribute_id,a.code,a.name,a.data_type,a.unit_dimension,a.default_unit,a.default_values,a.sku_capable,a.filter_capable,a.value_policy,
		COALESCE((SELECT JSON_ARRAYAGG(JSON_OBJECT('id',o.option_id,'label',o.label,'hex',o.hex_color))
			OVER(ORDER BY o.sort_order,o.option_id ROWS BETWEEN UNBOUNDED PRECEDING AND UNBOUNDED FOLLOWING)
			FROM commerce_attribute_option o WHERE o.attribute_id=a.attribute_id AND o.enabled=1 LIMIT 1),JSON_ARRAY())
		FROM JSON_TABLE(?, '$[*]' COLUMNS(id VARCHAR(32) PATH '$')) src JOIN commerce_attribute a
		ON a.attribute_id=CONVERT(src.id USING ascii) COLLATE ascii_bin AND a.enabled=1 ORDER BY a.attribute_id`
	HGCommerceTemplateLibraryWriteSQL = HGCommerceTemplateLibrarySQL + ` FOR SHARE OF a`
	// 同类目行锁内替换一个版本槽，仅操作该类目、类型和状态下最多 40 个绑定。
	HGCommerceTemplateUsageDeleteSQL = `DELETE FROM commerce_template_attribute_usage WHERE category_id=? AND product_type=? AND published=?`
	HGCommerceTemplateUsageSaveSQL   = `INSERT INTO commerce_template_attribute_usage(category_id,product_type,published,attribute_id,is_sale)
		SELECT ?,?,?,a.attribute_id,src.kind='sale'
		FROM JSON_TABLE(?, '$[*]' COLUMNS(id VARCHAR(32) PATH '$.attributeId',kind VARCHAR(16) PATH '$.kind')) src
		JOIN commerce_attribute a ON a.attribute_id=CONVERT(src.id USING ascii) COLLATE ascii_bin`
	// 旧内联协议的独立属性继续可写；若使用已登记 ID，显式收回的能力不能借内联写入绕过。
	HGCommerceTemplateInlineCapabilitiesSQL = `SELECT a.attribute_id,a.sku_capable,a.filter_capable,a.value_policy IS NOT NULL
		FROM JSON_TABLE(?, '$[*]' COLUMNS(id VARCHAR(32) PATH '$')) src JOIN commerce_attribute a
		ON a.attribute_id=CONVERT(src.id USING ascii) COLLATE ascii_bin ORDER BY a.attribute_id`
	HGCommerceTemplateInlineCapabilitiesWriteSQL = HGCommerceTemplateInlineCapabilitiesSQL + ` FOR SHARE OF a`
	// 发布视图以类目主键游标翻页，每页最多 201 行。模板存在性按每层做索引点查，不读取属性 JSON。
	HGCommercePublishCategoryPageSQL = `SELECT c.id,c.name,COALESCE(c.parent_id,''),c.depth,c.image_url,
		CONCAT_WS(' / ',ggg.name,gg.name,g.name,p.name,c.name),
		EXISTS(SELECT 1 FROM commerce_category_template t WHERE t.category_id=c.id` + hgCommercePublishedPhysicalSource + `),
		EXISTS(SELECT 1 FROM commerce_category_template t WHERE t.category_id=c.id AND t.product_type='MEMBERSHIP_CARD' AND t.effective_hash IS NULL AND t.published=1),
		(EXISTS(SELECT 1 FROM commerce_category_template t WHERE t.category_id=p.id` + hgCommercePublishedPhysicalSource + `)
		OR EXISTS(SELECT 1 FROM commerce_category_template t WHERE t.category_id=g.id` + hgCommercePublishedPhysicalSource + `)
		OR EXISTS(SELECT 1 FROM commerce_category_template t WHERE t.category_id=gg.id` + hgCommercePublishedPhysicalSource + `)
		OR EXISTS(SELECT 1 FROM commerce_category_template t WHERE t.category_id=ggg.id` + hgCommercePublishedPhysicalSource + `))
		FROM commerce_category c JOIN mall_merchant shop ON shop.merchant_id=? AND shop.status=1
		LEFT JOIN commerce_category p ON p.id=c.parent_id AND p.status=1 AND p.regulated=0
		LEFT JOIN commerce_category g ON g.id=p.parent_id AND g.status=1 AND g.regulated=0
		LEFT JOIN commerce_category gg ON gg.id=g.parent_id AND gg.status=1 AND gg.regulated=0
		LEFT JOIN commerce_category ggg ON ggg.id=gg.parent_id AND ggg.status=1 AND ggg.regulated=0
		WHERE c.id>? AND c.id<>? AND ` + hgCommerceCategoryLeafCheck + ` AND ` + hgCommerceShopCategoryPredicate + `
		AND c.depth=1+(p.id IS NOT NULL)+(g.id IS NOT NULL)+(gg.id IS NOT NULL)+(ggg.id IS NOT NULL)
		ORDER BY c.id LIMIT ?`
)
