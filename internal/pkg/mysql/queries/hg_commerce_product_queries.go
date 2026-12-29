package SQLQueriesPackage

// 生产 CNY 商品 SQL 仅访问 commerce_*；所有 ID 点查走唯一键，列表走 (merchant_id,id)/(category_id,sale_status,id)/(audit_status,id)，单页最多 21 行。
const (
	HGCommerceMerchantSQL     = `SELECT merchant_id FROM mall_merchant WHERE user_id=? AND status=1`
	HGCommerceMerchantLockSQL = `SELECT merchant_id FROM mall_merchant WHERE user_id=? AND status=1 FOR UPDATE`
	HGCommerceCategorySQL     = `SELECT c.id,c.name,c.parent_id,c.depth,c.image_url FROM commerce_category c
		JOIN mall_merchant shop ON shop.merchant_id=? AND shop.status=1
		WHERE c.status=1 AND c.regulated=0 AND c.publish_enabled=1 AND ` + hgCommerceShopCategoryPredicate + `
		AND NOT EXISTS (SELECT 1 FROM commerce_category child WHERE child.parent_id=c.id AND child.status=1) ORDER BY c.id LIMIT 200`
	// 管理列表包含启用的普通父子类目；按主键稳定排序、最多 200 条，分页及容量上限后续需单独设计。
	HGCommerceAdminCategorySQL = `SELECT id,name,parent_id,depth,image_url FROM commerce_category WHERE status=1 AND regulated=0 ORDER BY id LIMIT 200`
	// 运维树用主键游标分段拉取；保留原数组协议供旧客户端使用。
	HGCommerceAdminCategoryPageSQL = `SELECT id,name,parent_id,depth,image_url,regulated,publish_enabled
		FROM commerce_category WHERE id>? AND status=1 ORDER BY id LIMIT 201`
	// 类目下钻只读直属子节点；依赖 idx_commerce_category_parent(parent_id,status,id)，最多返回 200 项。
	HGCommerceChildCategorySQL = `SELECT id,name,parent_id,depth,image_url FROM commerce_category WHERE parent_id=? AND status=1 AND regulated=0 ORDER BY id LIMIT 200`
	// 买家入口只返回一级普通类目；依赖 idx_commerce_category_parent，限制响应规模。
	HGCommerceRootCategorySQL = `SELECT id,name,parent_id,depth,image_url FROM commerce_category WHERE parent_id IS NULL AND status=1 AND regulated=0 ORDER BY id LIMIT 200`
	// 虚拟 M币入口只在指定普通父类目已启用且尚可添加子节点时出现；主键点查，不加事务锁。
	HGCommercePublicVirtualParentSQL    = `SELECT depth FROM commerce_category WHERE id=? AND status=1 AND regulated=0 LIMIT 1`
	HGCommerceCategoryParentSQL         = `SELECT depth,regulated FROM commerce_category WHERE id=? AND status=1 FOR UPDATE`
	HGCommerceCategoryInsertSQL         = `INSERT INTO commerce_category(id,parent_id,depth,name,regulated,image_url) VALUES(?,?,?,?,?,?)`
	HGCommerceCategoryInheritPublishSQL = `UPDATE commerce_category c JOIN commerce_category p ON p.id=?
		SET c.publish_enabled=p.publish_enabled WHERE c.id=? AND p.publish_enabled=0`
	HGCommerceCategoryNavigationMismatchSQL = `SELECT p.publish_enabled<>c.publish_enabled
		FROM commerce_category p JOIN commerce_category c ON c.id=? WHERE p.id=?`
	HGCommerceCategoryReplaySQL      = `SELECT parent_id,depth,name,regulated,image_url,status FROM commerce_category WHERE id=? FOR UPDATE`
	HGCommerceCategoryEditLockSQL    = `SELECT parent_id,depth,name,regulated,image_url FROM commerce_category WHERE id=? AND status=1 FOR UPDATE`
	HGCommerceCategoryAnyChildSQL    = `SELECT EXISTS(SELECT 1 FROM commerce_category WHERE parent_id=? LIMIT 1)`
	HGCommerceCategoryUpdateSQL      = `UPDATE commerce_category SET id=?,parent_id=?,depth=?,name=?,image_url=? WHERE id=? AND status=1`
	HGCommerceCategoryDeleteLockSQL  = `SELECT id FROM commerce_category WHERE id=? AND status=1 FOR UPDATE`
	HGCommerceCategoryChildExistsSQL = `SELECT EXISTS(SELECT 1 FROM commerce_category WHERE parent_id=? AND status=1 LIMIT 1)`
	// 受保护引用只走类目索引点查，包括尚未切换到线上的新类目。
	HGCommerceCategoryProductExistsSQL = `WITH target AS (SELECT id FROM commerce_category WHERE id=?)
		SELECT EXISTS(SELECT 1 FROM target JOIN commerce_product p ON p.category_id=target.id
		UNION ALL SELECT 1 FROM target JOIN commerce_product_version v ON v.category_id=target.id)`
	HGCommerceCategoryDisableSQL = `UPDATE commerce_category SET status=0 WHERE id=? AND status=1`
	hgCommerceCategoryLeafCheck  = `c.status=1 AND c.regulated=0 AND c.publish_enabled=1 AND NOT EXISTS
		(SELECT 1 FROM commerce_category child WHERE child.parent_id=c.id AND child.status=1)`
	HGCommerceCategoryLeafSQL        = `SELECT c.id FROM commerce_category c WHERE c.id=? AND ` + hgCommerceCategoryLeafCheck + ` LIMIT 1 FOR UPDATE`
	hgCommerceShopCategoryPredicate  = `(shop.commerce_category_allowlist IS NULL OR JSON_CONTAINS(shop.commerce_category_allowlist,JSON_QUOTE(c.id)))`
	HGCommerceShopCategoryAllowedSQL = `SELECT c.id FROM commerce_category c JOIN mall_merchant shop ON shop.merchant_id=? AND shop.status=1
		WHERE c.id=? AND ` + hgCommerceCategoryLeafCheck + ` AND ` + hgCommerceShopCategoryPredicate
	HGCommerceShopCategoryLockSQL = HGCommerceShopCategoryAllowedSQL + ` FOR UPDATE OF c,shop`
	HGCommerceCreateReplaySQL     = `SELECT request_hash,product_id FROM commerce_publish_request WHERE merchant_id=? AND request_id=?`
	HGCommerceCreateProductSQL    = `INSERT INTO commerce_product(product_id,merchant_id,category_id) VALUES(?,?,?)`
	HGCommerceCreateVersionSQL    = `INSERT INTO commerce_product_version(product_id,content_version,title,subtitle,description,images_json) VALUES(?,?,?,?,?,?)`
	HGCommerceCreateSKUSQL        = `INSERT INTO commerce_sku(sku_id,product_id,content_version,sku_code,specs_json,spec_hash,price_cent,initial_stock) VALUES(?,?,?,?,?,?,?,?)`
	HGCommerceBindMediaSQL        = `UPDATE commerce_media SET product_id=?,status=2 WHERE image_hash=UNHEX(SHA2(?,256)) AND image_url=? AND user_id=? AND status=1`
	HGCommerceMediaReuseSQL       = `SELECT image_url FROM commerce_media WHERE image_hash=UNHEX(SHA2(?,256)) AND image_url=? AND user_id=? AND product_id=? AND status=2`
	HGCommerceCreateKeySQL        = `INSERT INTO commerce_publish_request(merchant_id,request_id,request_hash,product_id) VALUES(?,?,?,?)`
	HGCommerceOwnerLockSQL        = `SELECT p.merchant_id,p.category_id,p.audit_status,p.sale_status,p.version,p.draft_version,p.published_version FROM commerce_product p JOIN mall_merchant m ON m.merchant_id=p.merchant_id AND m.status=1 WHERE p.product_id=? AND m.user_id=? FOR UPDATE`
	HGCommerceOwnerSQL            = `SELECT p.merchant_id,p.category_id,p.audit_status,p.sale_status,p.version,p.draft_version,p.published_version FROM commerce_product p JOIN mall_merchant m ON m.merchant_id=p.merchant_id AND m.status=1 WHERE p.product_id=? AND m.user_id=?`
	HGCommerceProductStateSQL     = `UPDATE commerce_product SET audit_status=?,sale_status=?,version=version+1,draft_version=?,published_version=? WHERE product_id=? AND version=?`
	HGCommerceProductCategorySQL  = `UPDATE commerce_product SET category_id=?,version=version+1,draft_version=?,audit_status='DRAFT' WHERE product_id=? AND version=?`
	HGCommerceDraftStatusSQL      = `UPDATE commerce_product SET audit_status='PENDING',version=version+1 WHERE product_id=? AND audit_status='DRAFT' AND version=?`
	HGCommerceReviewLockSQL       = `SELECT p.audit_status,p.sale_status,p.version,p.draft_version,p.published_version,m.user_id,p.category_id FROM commerce_product p JOIN mall_merchant m ON m.merchant_id=p.merchant_id AND m.status=1 WHERE p.product_id=? FOR UPDATE`
	HGCommerceReviewDetailSQL     = `SELECT p.id,p.product_id,p.merchant_id,p.category_id,p.audit_status,p.sale_status,p.version,p.draft_version,p.published_version FROM commerce_product p JOIN mall_merchant m ON m.merchant_id=p.merchant_id AND m.status=1 WHERE p.product_id=? AND p.audit_status='PENDING' AND p.sale_status<>'BANNED'`
	HGCommerceReviewVersionSQL    = `UPDATE commerce_product_version SET reviewed_by=?,reject_reason=? WHERE product_id=? AND content_version=? AND reviewed_by IS NULL`
	HGCommerceMyPageSQL           = `SELECT p.id,p.product_id,p.merchant_id,COALESCE(v.category_id,p.category_id),p.audit_status,p.sale_status,p.version,p.draft_version,p.published_version,v.title,v.images_json,(SELECT MIN(s.price_cent) FROM commerce_sku s WHERE s.product_id=p.product_id AND s.content_version=p.draft_version),v.product_type,v.template_version FROM commerce_product p JOIN mall_merchant m ON m.merchant_id=p.merchant_id AND m.status=1 JOIN commerce_product_version v ON v.product_id=p.product_id AND v.content_version=p.draft_version WHERE m.user_id=? AND p.id<? ORDER BY p.id DESC LIMIT 21`
	HGCommerceReviewPageSQL       = `SELECT p.id,p.product_id,p.merchant_id,COALESCE(v.category_id,p.category_id),p.audit_status,p.sale_status,p.version,p.draft_version,p.published_version,v.title,v.images_json,(SELECT MIN(s.price_cent) FROM commerce_sku s WHERE s.product_id=p.product_id AND s.content_version=p.draft_version),v.product_type,v.template_version FROM commerce_product p JOIN mall_merchant m ON m.merchant_id=p.merchant_id AND m.status=1 JOIN commerce_product_version v ON v.product_id=p.product_id AND v.content_version=p.draft_version WHERE p.audit_status='PENDING' AND p.sale_status<>'BANNED' AND p.id<? ORDER BY p.id DESC LIMIT 21`
	HGCommercePublicPageSQL       = `SELECT ` + hgCommercePublicSummaryColumns + ` FROM commerce_product p
		JOIN commerce_product_version v ON v.product_id=p.product_id AND v.content_version=p.published_version
		JOIN commerce_category c ON c.id=p.category_id AND c.status=1 AND c.regulated=0
		JOIN mall_merchant m ON m.merchant_id=p.merchant_id AND m.status=1 ` + hgCommerceProjectionJoin + `
		WHERE p.sale_status='ON_SHELF' AND p.published_version>0 AND p.id<? ORDER BY p.id DESC LIMIT 21`
	// 买家选择父类目时递归到深度五，依赖 idx_commerce_category_parent 与 idx_commerce_product_category，
	// 按稳定 p.id 游标返回 21 条。大父类目跨 category_id 排序的成本须在生产索引及代表性数据上 EXPLAIN 验证。
	HGCommercePublicCategoryPageSQL = `WITH RECURSIVE subtree(id,depth) AS (
		SELECT id,depth FROM commerce_category WHERE id=? AND status=1 AND regulated=0
		UNION ALL SELECT child.id,child.depth FROM subtree s JOIN commerce_category child
			ON child.parent_id=s.id AND child.depth=s.depth+1 AND child.status=1 AND child.regulated=0 WHERE s.depth<5)
		SELECT /*+ MAX_EXECUTION_TIME(750) */ ` + hgCommercePublicSummaryColumns + ` FROM subtree c
		JOIN commerce_product p ON p.category_id=c.id JOIN commerce_product_version v ON v.product_id=p.product_id AND v.content_version=p.published_version
		JOIN mall_merchant m ON m.merchant_id=p.merchant_id AND m.status=1 ` + hgCommerceProjectionJoin + `
		WHERE p.sale_status='ON_SHELF' AND p.published_version>0 AND p.id<? ORDER BY p.id DESC LIMIT 21`
	HGCommerceVersionSQL = `SELECT title,subtitle,description,images_json,reject_reason,COALESCE(category_id,''),product_type,template_version,attributes_json,attribute_display_json,custom_specs_json
		FROM commerce_product_version WHERE product_id=? AND content_version=?`
	// SKU 按 (product_id,content_version,id) 顺序加载；库存按 (product_id,sku_code) 唯一键判断，不读取数量。
	HGCommerceSKUsSQL = `SELECT s.sku_id,s.sku_code,s.specs_json,COALESCE(o.price_cent,s.price_cent),s.initial_stock,s.spec_pairs_json,
		IF(o.version IS NULL,s.group_price_cent,o.group_price_cent),s.image_url,s.membership_plan_id,s.membership_plan_version,i.product_id IS NOT NULL
		FROM commerce_sku s LEFT JOIN commerce_inventory i ON i.product_id=s.product_id AND i.sku_code=s.sku_code
		LEFT JOIN commerce_sku_offer o ON o.product_id=s.product_id AND o.sku_code=s.sku_code
		WHERE s.product_id=? AND s.content_version=? ORDER BY s.id LIMIT 501`
	HGCommercePublicOneSQL          = `SELECT p.id,p.product_id,p.merchant_id,p.category_id,p.audit_status,p.sale_status,p.version,p.draft_version,p.published_version FROM commerce_product p JOIN commerce_category c ON c.id=p.category_id AND c.status=1 AND c.regulated=0 JOIN mall_merchant m ON m.merchant_id=p.merchant_id AND m.status=1 WHERE p.product_id=? AND p.sale_status='ON_SHELF' AND p.published_version>0`
	HGCommerceMediaCountSQL         = `SELECT COUNT(*) FROM commerce_media WHERE user_id=? AND status IN (0,1)`
	HGCommerceMediaReserveSQL       = `INSERT INTO commerce_media(user_id,image_url,storage_key,status) VALUES(?,?,?,0)`
	HGCommerceMediaReadySQL         = `UPDATE commerce_media SET status=1 WHERE image_hash=UNHEX(SHA2(?,256)) AND image_url=? AND user_id=? AND status=0`
	HGCommerceMediaRemovePendingSQL = `DELETE FROM commerce_media WHERE image_hash=UNHEX(SHA2(?,256)) AND image_url=? AND user_id=? AND status=0`
	// 商家清理不能越过盘点撤销窗口；按图片 URL 哈希及任务复合唯一键做点查。
	hgCommerceMediaNotReservedSQL = ` AND NOT EXISTS(SELECT 1 FROM media_removal_jobs j
	  WHERE j.source='legacy_commerce' AND j.resource_id=CAST(commerce_media.id AS CHAR CHARACTER SET ascii) AND j.phase='record')`
	HGCommerceMediaClaimDeleteSQL  = `UPDATE commerce_media SET status=3 WHERE image_hash=UNHEX(SHA2(?,256)) AND image_url=? AND user_id=? AND status=1` + hgCommerceMediaNotReservedSQL
	HGCommerceMediaKeySQL          = `SELECT storage_key,image_meta FROM commerce_media WHERE image_hash=UNHEX(SHA2(?,256)) AND image_url=? AND user_id=? AND status=3` + hgCommerceMediaNotReservedSQL
	HGCommerceMediaFinishDeleteSQL = `DELETE FROM commerce_media WHERE image_hash=UNHEX(SHA2(?,256)) AND image_url=? AND user_id=? AND status=3`
	HGCommerceMediaUndoDeleteSQL   = `UPDATE commerce_media SET status=1 WHERE image_hash=UNHEX(SHA2(?,256)) AND image_url=? AND user_id=? AND status=3`
	HGCommerceMediaUnusedSQL       = `SELECT image_url FROM commerce_media WHERE user_id=? AND status IN (1,3) ORDER BY id DESC LIMIT 20`
	// 商家图片管理按 idx_commerce_media_owner(user_id,status,id) 限定本人两个未绑定状态，按 ID 倒序取 20+1 条。
	// 工作台额度限制候选集，两个状态合并排序。TIMESTAMP 转为 Unix 毫秒，避免受连接时区影响。
	HGCommerceMediaUnusedPageSQL = `SELECT id,image_url,status,created_at,CAST(UNIX_TIMESTAMP(updated_at)*1000 AS UNSIGNED),image_meta
		FROM commerce_media WHERE user_id=? AND status IN (1,3) AND product_id IS NULL AND id<?
		ORDER BY id DESC LIMIT 21`
)
