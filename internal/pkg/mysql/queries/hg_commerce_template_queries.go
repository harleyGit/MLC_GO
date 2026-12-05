package SQLQueriesPackage

// 主键锁类目写，避免编辑模板与类目停用交叉。版本点查走主键，最新发布走专用复合索引。
const (
	HGCommerceTemplateLeafSQL = `SELECT c.id FROM commerce_category c WHERE c.id=? AND c.status=1 AND c.regulated=0
		AND NOT EXISTS(SELECT 1 FROM commerce_category child WHERE child.parent_id=c.id AND child.status=1)`
	HGCommerceTemplateCurrentSQL = `SELECT version,published,attributes FROM commerce_category_template
		WHERE category_id=? AND product_type=? AND published=1 ORDER BY version DESC LIMIT 1`
	HGCommerceTemplateVersionSQL = `SELECT version,published,attributes FROM commerce_category_template
		WHERE category_id=? AND product_type=? AND version=? AND published=1`
	HGCommerceTemplateLatestSQL = `SELECT version,published,attributes FROM commerce_category_template
		WHERE category_id=? AND product_type=? ORDER BY version DESC LIMIT 1`
	HGCommerceTemplateOtherTypeSQL = `SELECT EXISTS(SELECT 1 FROM commerce_category_template
		WHERE category_id=? AND product_type='MEMBERSHIP_CARD' AND published=1 LIMIT 1)`
	HGCommerceTemplateSaveSQL    = `INSERT INTO commerce_category_template(category_id,product_type,version,attributes,created_by) VALUES(?,?,?,?,?)`
	HGCommerceTemplatePublishSQL = `UPDATE commerce_category_template SET published=1,published_at=UTC_TIMESTAMP(3)
		WHERE category_id=? AND product_type=? AND version=? AND published=0`
	// 发布视图以类目主键游标翻页，每页最多 201 行。祖先通过主键点查；子类目走 (parent_id,status,id)。
	HGCommercePublishCategoryPageSQL = `SELECT c.id,c.name,COALESCE(c.parent_id,''),c.depth,c.image_url,
		CONCAT_WS(' / ',g.name,p.name,c.name),
		EXISTS(SELECT 1 FROM commerce_category_template t WHERE t.category_id=c.id AND t.product_type='PHYSICAL' AND t.published=1),
		EXISTS(SELECT 1 FROM commerce_category_template t WHERE t.category_id=c.id AND t.product_type='MEMBERSHIP_CARD' AND t.published=1)
		FROM commerce_category c
		LEFT JOIN commerce_category p ON p.id=c.parent_id AND p.status=1 AND p.regulated=0
		LEFT JOIN commerce_category g ON g.id=p.parent_id AND g.status=1 AND g.regulated=0
		WHERE c.id>? AND c.id<>? AND c.status=1 AND c.regulated=0
		AND (c.depth=1 OR (p.id IS NOT NULL AND (c.depth=2 OR g.id IS NOT NULL)))
		AND NOT EXISTS(SELECT 1 FROM commerce_category child WHERE child.parent_id=c.id AND child.status=1)
		ORDER BY c.id LIMIT ?`
)
