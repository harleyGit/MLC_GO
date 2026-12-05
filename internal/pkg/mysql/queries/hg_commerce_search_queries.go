package SQLQueriesPackage

// HGCommerceSearchPageSQL 先用 (category_id,sale_status,id) 游标取 21 个 SPU，再按 (product_id,content_version,id) 核对 SKU。
// 基础条件核对候选的发布版本；销售条件同一 SKU 必须满足各组选项 OR 的交集，且 SKU 未停售。
// 最多 21×500 款候选 SKU × 8 组条件；稀疏结果按已扫描 SPU 继续翻页，不全库扫描或 COUNT。
const HGCommerceSearchPageSQL = `WITH candidate AS (
	SELECT p.id FROM commerce_product p FORCE INDEX (idx_commerce_product_category)
	JOIN commerce_category c ON c.id=p.category_id AND c.status=1 AND c.regulated=0
	JOIN mall_merchant m ON m.merchant_id=p.merchant_id AND m.status=1
	JOIN commerce_product_version v ON v.product_id=p.product_id AND v.content_version=p.published_version AND v.product_type=?
	WHERE p.category_id=? AND p.sale_status='ON_SHELF' AND p.id<? ORDER BY p.id DESC LIMIT 21
), base_filters AS (SELECT options FROM JSON_TABLE(?, '$[*]' COLUMNS(options JSON PATH '$')) f),
   sale_filters AS (SELECT options FROM JSON_TABLE(?, '$[*]' COLUMNS(options JSON PATH '$')) f)
SELECT /*+ MAX_EXECUTION_TIME(750) */ ` + hgCommercePublicSummaryColumns + `,
	CASE WHEN EXISTS(SELECT 1 FROM base_filters f
		WHERE NOT COALESCE(JSON_OVERLAPS(v.attribute_filter_pairs_json,f.options),0)) THEN ''
	ELSE COALESCE((SELECT s.sku_id FROM commerce_sku s
		LEFT JOIN commerce_sku_offer o ON o.product_id=s.product_id AND o.sku_code=s.sku_code
		WHERE s.product_id=p.product_id AND s.content_version=p.published_version AND COALESCE(o.disabled,0)=0
		AND NOT EXISTS(SELECT 1 FROM sale_filters f
			WHERE NOT COALESCE(JSON_OVERLAPS(COALESCE(s.filter_pairs_json,s.spec_pairs_json),f.options),0))
		ORDER BY s.id LIMIT 1),'') END
	FROM candidate k JOIN commerce_product p ON p.id=k.id
	JOIN commerce_product_version v ON v.product_id=p.product_id AND v.content_version=p.published_version
	JOIN mall_merchant m ON m.merchant_id=p.merchant_id ` + hgCommerceProjectionJoin + ` ORDER BY p.id DESC`
