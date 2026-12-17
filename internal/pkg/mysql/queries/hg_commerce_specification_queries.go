package SQLQueriesPackage

// 内容版本写入由商品行锁保护；复用原有商品、审核版本及媒体表。
const (
	HGCommerceCreateStructuredVersionSQL = `INSERT INTO commerce_product_version
		(product_id,content_version,title,subtitle,description,images_json,category_id,product_type,template_version,attributes_json,attribute_display_json,custom_specs_json,attribute_filter_pairs_json)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`
	HGCommerceVersionCustomSpecsSQL = `SELECT custom_specs_json FROM commerce_product_version WHERE product_id=? AND content_version=?`
	HGCommerceVersionSpecHashesSQL  = `SELECT LOWER(HEX(spec_hash)) FROM commerce_sku
		WHERE product_id=? AND content_version=? ORDER BY id LIMIT 501`
	HGCommerceDraftVersionStateSQL = `UPDATE commerce_product SET version=version+1,draft_version=?,audit_status='DRAFT'
		WHERE product_id=? AND version=?`
	HGCommerceSetApprovedStateSQL = `UPDATE commerce_product SET category_id=?,audit_status='APPROVED',version=version+1,published_version=draft_version
		WHERE product_id=? AND version=? AND audit_status='PENDING'`
	// 商品内容版本按 (product_id,content_version) 点查；旧版本 category_id 为 NULL、template_version 为 0。
	HGCommerceVersionTemplateSQL = `SELECT COALESCE(category_id,''),product_type,template_version FROM commerce_product_version
		WHERE product_id=? AND content_version=?`
	// 至多 500 条候选，分别按商品 + 实例哈希、旧哈希、编码的唯一键访问；旧哈希用于保留历史 SKU。
	HGCommerceSKUIdentityLookupSQL = `WITH candidates AS (
		SELECT j.* FROM JSON_TABLE(?, '$[*]' COLUMNS(
			hash CHAR(64) PATH '$.hash', match_hash CHAR(64) PATH '$.matchHash',
			code VARCHAR(100) CHARACTER SET ascii COLLATE ascii_bin PATH '$.code')) j
		)
		SELECT h.sku_id,h.sku_code,LOWER(HEX(h.spec_hash)),LOWER(HEX(h.spec_value_hash))
		FROM candidates j JOIN commerce_sku_identity h ON h.product_id=? AND h.spec_value_hash=UNHEX(j.match_hash)
		UNION DISTINCT
		SELECT h.sku_id,h.sku_code,LOWER(HEX(h.spec_hash)),LOWER(HEX(h.spec_value_hash))
		FROM candidates j JOIN commerce_sku_identity h ON h.product_id=? AND h.spec_hash=UNHEX(j.hash)
		UNION DISTINCT
		SELECT h.sku_id,h.sku_code,LOWER(HEX(h.spec_hash)),LOWER(HEX(h.spec_value_hash))
		FROM candidates j JOIN commerce_sku_identity h ON h.product_id=? AND h.sku_code=j.code`
	// JSON_TABLE 批量写最多 500 款，避免在商品事务中为每款执行一次数据库往返。
	HGCommerceSKUIdentityInsertSQL = `INSERT INTO commerce_sku_identity(product_id,spec_hash,spec_value_hash,sku_id,sku_code)
		SELECT ?,UNHEX(j.hash),UNHEX(j.match_hash),j.id,j.code
		FROM JSON_TABLE(?, '$[*]' COLUMNS(hash CHAR(64) PATH '$.hash',match_hash CHAR(64) PATH '$.matchHash',
			id VARCHAR(64) PATH '$.id',code VARCHAR(100) PATH '$.code')) j`
	// 按 SKU ID 唯一键更新缺失的实例哈希，最多 500 条；既有实例哈希不覆盖。
	HGCommerceSKUIdentityBindSpecValuesSQL = `UPDATE commerce_sku_identity h
		JOIN JSON_TABLE(?, '$[*]' COLUMNS(id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin PATH '$.id',
			match_hash CHAR(64) PATH '$.matchHash')) j ON h.sku_id=j.id
		SET h.spec_value_hash=UNHEX(j.match_hash) WHERE h.product_id=? AND h.spec_value_hash IS NULL`
	HGCommerceStructuredSKUsInsertSQL = `INSERT INTO commerce_sku
		(sku_id,product_id,content_version,sku_code,specs_json,spec_hash,price_cent,initial_stock,spec_pairs_json,group_price_cent,image_url,membership_plan_id,membership_plan_version,filter_pairs_json)
		SELECT j.id,?,?,j.code,j.specs,UNHEX(j.hash),j.price,j.stock,j.pairs,j.groupPrice,j.image,j.plan,j.planVersion,j.filterPairs
		FROM JSON_TABLE(?, '$[*]' COLUMNS(
			row_order FOR ORDINALITY,
			id VARCHAR(64) PATH '$.id', code VARCHAR(100) PATH '$.code', hash CHAR(64) PATH '$.hash',
			specs JSON PATH '$.specs', pairs JSON PATH '$.pairs', price BIGINT PATH '$.price',
			stock BIGINT PATH '$.stock', groupPrice BIGINT PATH '$.groupPrice', image VARCHAR(1024) PATH '$.image',
			plan VARCHAR(64) PATH '$.plan', planVersion INT PATH '$.planVersion', filterPairs JSON PATH '$.filterPairs'
		)) j ORDER BY j.row_order`
	// 至多五层，通过源版本索引检查实物规则。第三个参数控制是否额外检查本层；
	// 会员模板仅在原叶子独占商品类型时阻止旧实物写入，不向下传递准入。
	HGCommerceLegacyTemplateAllowedSQL = hgCommerceTemplatePath + ` SELECT NOT EXISTS(
		SELECT 1 FROM path p WHERE (p.id<>? OR ?) AND (
			EXISTS(SELECT 1 FROM commerce_category_template t WHERE t.category_id=p.id` + hgCommercePublishedPhysicalSource + `)
			OR (p.id=? AND EXISTS(SELECT 1 FROM commerce_category_template t WHERE t.category_id=p.id
				AND t.product_type='MEMBERSHIP_CARD' AND t.effective_hash IS NULL AND t.published=1))))`
)
