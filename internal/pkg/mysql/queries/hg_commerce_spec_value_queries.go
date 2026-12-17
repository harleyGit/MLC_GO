package SQLQueriesPackage

const (
	// 商品短事务内批量写一个版本，至多 5×20 个实例；媒体按 URL 哈希唯一键核对当前商品。
	HGCommerceSpecValuesInsertSQL = `INSERT INTO commerce_product_spec_value
		(spu_id,content_version,attribute_id,spec_value_id,input_value,standard_option_id,value_source,
		 display_label,normalized_label,value_json,image_asset_id,sort_order,created_at)
		SELECT v.product_id,v.content_version,j.attribute,UNHEX(j.id),j.input,j.standard,j.source,
			j.label,j.normalized,j.typed,m.id,j.position,v.created_at
		FROM commerce_product_version v
		JOIN JSON_TABLE(?, '$[*]' COLUMNS(
			attribute VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin PATH '$.attributeId',
			id CHAR(64) CHARACTER SET ascii COLLATE ascii_bin PATH '$.specValueId',
			input VARCHAR(72) PATH '$.valueId', standard VARCHAR(32) PATH '$.standardOptionId', source VARCHAR(16) PATH '$.source',
			label VARCHAR(128) PATH '$.label', normalized VARCHAR(128) PATH '$.normalizedLabel', typed JSON PATH '$.value',
			image VARCHAR(1024) PATH '$.imageURL', position SMALLINT UNSIGNED PATH '$.sortOrder'
		)) j
		LEFT JOIN commerce_media m ON m.image_hash=UNHEX(SHA2(j.image,256)) AND m.product_id=v.product_id AND m.status=2
		WHERE v.product_id=? AND v.content_version=?`

	// 关联只接受同一商品已写入的 SKU 版本；JSON 展开最多 500×5 对，实例归属由复合外键校验。
	HGCommerceSKUSpecValuesInsertSQL = `INSERT INTO commerce_sku_spec
		(sku_id,content_version,spu_id,attribute_id,spec_value_id,sort_order)
		SELECT s.sku_id,s.content_version,s.product_id,j.attribute,UNHEX(j.value_id),j.position
		FROM JSON_TABLE(?, '$[*]' COLUMNS(
			sku_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin PATH '$.id',
			NESTED PATH '$.values[*]' COLUMNS(
				position FOR ORDINALITY, attribute VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin PATH '$.attributeId',
				value_id CHAR(64) CHARACTER SET ascii COLLATE ascii_bin PATH '$.specValueId')
		)) j
		JOIN commerce_sku s ON s.sku_id=j.sku_id AND s.content_version=? AND s.product_id=?
		WHERE j.attribute IS NOT NULL`

	// 公开矩阵每款通过 (sku_id,content_version,attribute_id) 读取至多五个关联。由 Go 恢复关联次序。
	// 旧实例在回填前仍从该 SKU 的原始快照读，不跨版本补名称、归类或规格图。
	hgCommerceSKUPublicSpecValuesSQL = `COALESCE((
		SELECT JSON_ARRAYAGG(JSON_OBJECT('attributeId',v.attribute_id,'valueId',v.input_value,
			'specValueId',LOWER(HEX(v.spec_value_id)),'label',v.display_label,'standardOptionId',v.standard_option_id,
			'source',v.value_source,'imageURL',m.image_url,'sortOrder',l.sort_order))
		FROM commerce_sku_spec l
		JOIN commerce_product_spec_value v ON v.spu_id=l.spu_id AND v.content_version=l.content_version
			AND v.attribute_id=l.attribute_id AND v.spec_value_id=l.spec_value_id
		LEFT JOIN commerce_media m ON m.id=v.image_asset_id AND m.product_id=v.spu_id AND m.status=2
		WHERE l.sku_id=s.sku_id AND l.content_version=s.content_version AND l.spu_id=s.product_id
	),s.spec_pairs_json)`

	// 按版本主键推进有界游标；包括无规格的旧版本，避免稀疏匹配引发一次无界扫描。
	HGCommerceSpecBackfillPageSQL = `SELECT product_id,content_version,template_version>0 FROM commerce_product_version
		WHERE product_id>? OR (product_id=? AND content_version>?) ORDER BY product_id,content_version LIMIT ?`
	// 与商品编辑、审核及成交采用相同的首把锁；单次只锁一个商品，提交前写完整矩阵。
	HGCommerceSpecBackfillProductLockSQL = `SELECT id FROM commerce_product WHERE product_id=? FOR UPDATE`
	// 商品锁保护回填期间身份不变；已完成的版本直接跳过。
	HGCommerceSpecBackfillVersionSQL = `SELECT COALESCE(v.category_id,p.category_id),v.product_type,v.template_version,
		v.custom_specs_json,v.presentation_json,EXISTS(
			SELECT 1 FROM commerce_product_spec_value sv WHERE sv.spu_id=v.product_id AND sv.content_version=v.content_version)
		FROM commerce_product_version v JOIN commerce_product p ON p.product_id=v.product_id
		WHERE v.product_id=? AND v.content_version=?`
	// (product_id,content_version,id) 范围读取；用身份唯一键核对原 SKU，不装载价格或库存。
	HGCommerceSpecBackfillSKUsSQL = `SELECT s.sku_id,s.specs_json,s.spec_pairs_json,h.sku_id,LOWER(HEX(h.spec_value_hash))
		FROM commerce_sku s LEFT JOIN commerce_sku_identity h ON h.sku_id=s.sku_id AND h.product_id=s.product_id AND h.sku_code=s.sku_code
		WHERE s.product_id=? AND s.content_version=? ORDER BY s.id LIMIT 501`
)
