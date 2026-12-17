package SQLQueriesPackage

const (
	// 商品锁下只聚合一个已发布版本，至多 500 款；库存扣减不刷新价格投影。
	HGCommerceProjectionRefreshSQL = `INSERT INTO commerce_product_projection
		(product_id,content_version,source_version,min_price_cent,max_price_cent,min_group_price_cent,sku_count)
		SELECT * FROM (
			SELECT p.product_id,p.published_version AS new_content,p.version AS new_version,
			COALESCE(MIN(CASE WHEN COALESCE(o.disabled,0)=0 THEN COALESCE(o.price_cent,s.price_cent) END),0) AS new_min,
			COALESCE(MAX(CASE WHEN COALESCE(o.disabled,0)=0 THEN COALESCE(o.price_cent,s.price_cent) END),0) AS new_max,
			MIN(CASE WHEN COALESCE(o.disabled,0)=0 THEN IF(o.version IS NULL,s.group_price_cent,o.group_price_cent) END) AS new_group,
			COUNT(s.sku_id) AS new_count
			FROM commerce_product p JOIN commerce_sku s ON s.product_id=p.product_id AND s.content_version=p.published_version
			LEFT JOIN commerce_sku_offer o ON o.product_id=s.product_id AND o.sku_code=s.sku_code
			WHERE p.product_id=? GROUP BY p.product_id,p.published_version,p.version
		) summary
		ON DUPLICATE KEY UPDATE
			content_version=IF(source_version<=new_version,new_content,content_version),
			min_price_cent=IF(source_version<=new_version,new_min,min_price_cent),
			max_price_cent=IF(source_version<=new_version,new_max,max_price_cent),
			min_group_price_cent=IF(source_version<=new_version,new_group,min_group_price_cent),
			sku_count=IF(source_version<=new_version,new_count,sku_count),
			source_version=GREATEST(source_version,new_version)`
	// 已存在的旧商品缺投影时，仅在当前游标页内计算历史最低价；新商品命中唯一键读模型。
	hgCommercePublicSummaryColumns = `p.id,p.product_id,p.merchant_id,p.category_id,p.audit_status,p.sale_status,p.version,p.draft_version,p.published_version,
		v.title,v.images_json,
		COALESCE(pr.min_price_cent,(SELECT MIN(s.price_cent) FROM commerce_sku s WHERE s.product_id=p.product_id AND s.content_version=p.published_version)),
		v.product_type,v.template_version,COALESCE(pr.max_price_cent,0),pr.min_group_price_cent,COALESCE(pr.sku_count,0),m.shop_name`
	hgCommerceProjectionJoin = `LEFT JOIN commerce_product_projection pr ON pr.product_id=p.product_id AND pr.content_version=p.published_version`
	// 摘要使用唯一点查的主表、审核版本、店铺及读模型，不携带 SKU 矩阵。
	HGCommerceOneSummarySQL = `SELECT p.product_id,p.merchant_id,p.category_id,p.published_version,p.version,
		v.title,v.subtitle,v.description,v.images_json,v.product_type,v.template_version,v.attribute_display_json,m.shop_name,
		COALESCE(pr.min_price_cent,(SELECT MIN(s.price_cent) FROM commerce_sku s WHERE s.product_id=p.product_id AND s.content_version=p.published_version),0),
		COALESCE(pr.max_price_cent,0),pr.min_group_price_cent,COALESCE(pr.sku_count,0),
		JSON_REMOVE(v.presentation_json,'$.document','$.keywords','$.merchantCode','$.defaultSpec'),c.name
		FROM commerce_product p
		JOIN commerce_product_version v ON v.product_id=p.product_id AND v.content_version=p.published_version
		JOIN commerce_category c ON c.id=p.category_id AND c.regulated=0 AND c.status=1
		JOIN mall_merchant m ON m.merchant_id=p.merchant_id AND m.status=1
		` + hgCommerceProjectionJoin + `
		WHERE p.product_id=? AND p.sale_status='ON_SHELF' AND p.published_version>0`
	// 同店推荐只从最近 100 条商品候选挑选 4 条，通过 (merchant_id,id) 倒序范围读取；
	// 结果不是店铺全量目录，店铺、类目或商品状态失效会在同一查询内排除。
	HGCommerceShopRecommendationsSQL = `SELECT /*+ MAX_EXECUTION_TIME(500) */ ` + hgCommercePublicSummaryColumns + `
		FROM (
			SELECT p.* FROM commerce_product p JOIN commerce_product anchor ON anchor.product_id=? AND anchor.merchant_id=p.merchant_id
			JOIN commerce_category origin ON origin.id=anchor.category_id AND origin.status=1 AND origin.regulated=0
			WHERE p.merchant_id=? AND anchor.sale_status='ON_SHELF' AND anchor.published_version>0 ORDER BY p.id DESC LIMIT 100
		) p
		JOIN commerce_product_version v ON v.product_id=p.product_id AND v.content_version=p.published_version
		JOIN commerce_category c ON c.id=p.category_id AND c.status=1 AND c.regulated=0
		JOIN mall_merchant m ON m.merchant_id=p.merchant_id AND m.status=1 ` + hgCommerceProjectionJoin + `
		WHERE p.sale_status='ON_SHELF' AND p.published_version>0 AND p.product_id<>? ORDER BY p.id DESC LIMIT 4`
	// 矩阵走 (product_id,content_version,id)，不返回库存精确值；多读一行用于容量校验。
	HGCommerceSKUOptionsSQL = `SELECT s.sku_id,s.specs_json,` + hgCommerceSKUPublicSpecValuesSQL + `,COALESCE(o.price_cent,s.price_cent),
		IF(o.version IS NULL,s.group_price_cent,o.group_price_cent),s.image_url,
		COALESCE(i.available,0)>0,COALESCE(o.disabled,0)
		FROM commerce_sku s LEFT JOIN commerce_sku_offer o ON o.product_id=s.product_id AND o.sku_code=s.sku_code
		LEFT JOIN commerce_inventory i ON i.product_id=s.product_id AND i.sku_code=s.sku_code
		WHERE s.product_id=? AND s.content_version=? ORDER BY s.id LIMIT 501`
)
