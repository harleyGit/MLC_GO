package SQLQueriesPackage

const (
	// 新模板 SKU 首次审核时写入权威价格；同编码已有价格和运营停用状态不被后续版本覆盖。
	HGCommerceOfferEnsureSQL = `INSERT INTO commerce_sku_offer(product_id,sku_code,price_cent,group_price_cent)
		SELECT product_id,sku_code,price_cent,group_price_cent FROM commerce_sku WHERE product_id=? AND content_version=?
		ORDER BY sku_code ON DUPLICATE KEY UPDATE commerce_sku_offer.product_id=commerce_sku_offer.product_id`
	// 只读当前商品指定审核版本，SKU、报价和库存均通过索引访问；最多 501 行用于上限校验。
	HGCommerceOffersSQL = `SELECT s.sku_id,s.sku_code,s.specs_json,COALESCE(o.price_cent,s.price_cent),
		IF(o.version IS NULL,s.group_price_cent,o.group_price_cent),COALESCE(o.disabled,0),COALESCE(o.version,0),
		COALESCE(i.available,0),COALESCE(i.reserved,0),COALESCE(i.sold,0),COALESCE(i.version,0)
		FROM commerce_sku s
		LEFT JOIN commerce_sku_offer o ON o.product_id=s.product_id AND o.sku_code=s.sku_code
		LEFT JOIN commerce_inventory i ON i.product_id=s.product_id AND i.sku_code=s.sku_code
		WHERE s.product_id=? AND s.content_version=? ORDER BY s.id LIMIT 501`
	// 从商品行锁与对应库存版本进入，点更新一款 SKU；库存流水使用既有审计表。
	HGCommerceOfferInsertSQL = `INSERT INTO commerce_sku_offer(product_id,sku_code,price_cent,group_price_cent,disabled) VALUES(?,?,?,?,?)`
	HGCommerceOfferUpdateSQL = `UPDATE commerce_sku_offer SET price_cent=?,group_price_cent=?,disabled=?,version=version+1
		WHERE product_id=? AND sku_code=? AND version=?`
	HGCommerceOfferVersionSQL = `UPDATE commerce_product SET version=version+1 WHERE product_id=? AND version=?`
)
