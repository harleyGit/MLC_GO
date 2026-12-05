package SQLQueriesPackage

// HGCommerceSearchPageSQL 先用 (category_id,sale_status,id) 游标取 21 个 SPU，再按 (product_id,content_version,id) 核对 SKU。
// JSON 条件只在候选窗口内检查，同一条 SKU 必须同时包含所有规格。稀疏结果也按已扫描 SPU 继续翻页，不全库扫描或 COUNT。
const HGCommerceSearchPageSQL = `WITH candidate AS (
	SELECT p.id FROM commerce_product p FORCE INDEX (idx_commerce_product_category)
	JOIN commerce_category c ON c.id=p.category_id AND c.status=1 AND c.regulated=0
	JOIN mall_merchant m ON m.merchant_id=p.merchant_id AND m.status=1
	JOIN commerce_product_version v ON v.product_id=p.product_id AND v.content_version=p.published_version AND v.product_type=?
	WHERE p.category_id=? AND p.sale_status='ON_SHELF' AND p.id<? ORDER BY p.id DESC LIMIT 21
)
SELECT /*+ MAX_EXECUTION_TIME(750) */ ` + hgCommercePublicSummaryColumns + `,
	COALESCE((SELECT s.sku_id FROM commerce_sku s
		LEFT JOIN commerce_sku_offer o ON o.product_id=s.product_id AND o.sku_code=s.sku_code
		WHERE s.product_id=p.product_id AND s.content_version=p.published_version AND COALESCE(o.disabled,0)=0
		AND JSON_CONTAINS(s.spec_pairs_json,CAST(? AS JSON)) ORDER BY s.id LIMIT 1),'')
	FROM candidate k JOIN commerce_product p ON p.id=k.id
	JOIN commerce_product_version v ON v.product_id=p.product_id AND v.content_version=p.published_version
	JOIN mall_merchant m ON m.merchant_id=p.merchant_id ` + hgCommerceProjectionJoin + ` ORDER BY p.id DESC`
