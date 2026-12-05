package SQLQueriesPackage

const (
	// 本人购物车最多 50 行，按插入顺序展示。停售信息以当前商品、店铺及类目状态为准。
	HGCommerceCartListSQL = `SELECT x.product_id,x.sku_id,x.quantity,COALESCE(v.title,''),COALESCE(v.product_type,''),
		COALESCE(s.specs_json,JSON_OBJECT()),COALESCE(o.price_cent,s.price_cent,0),COALESCE(i.available,0)>=x.quantity AND s.sku_id IS NOT NULL AND COALESCE(o.disabled,0)=0
		FROM commerce_cart_item x
		LEFT JOIN commerce_product p ON p.product_id=x.product_id AND p.sale_status='ON_SHELF' AND p.published_version>0
		LEFT JOIN commerce_category c ON c.id=p.category_id AND c.status=1 AND c.regulated=0
		LEFT JOIN mall_merchant m ON m.merchant_id=p.merchant_id AND m.status=1
		LEFT JOIN commerce_product_version v ON v.product_id=p.product_id AND v.content_version=p.published_version AND c.id IS NOT NULL AND m.merchant_id IS NOT NULL
		LEFT JOIN commerce_sku s ON s.product_id=v.product_id AND s.content_version=v.content_version AND s.sku_id=x.sku_id
		LEFT JOIN commerce_sku_offer o ON o.product_id=s.product_id AND o.sku_code=s.sku_code
		LEFT JOIN commerce_inventory i ON i.product_id=s.product_id AND i.sku_code=s.sku_code
		WHERE x.user_id=? ORDER BY x.id DESC LIMIT 51`
	HGCommerceCartEligibleSQL = `SELECT p.merchant_id,v.product_type FROM commerce_product p
		JOIN commerce_category c ON c.id=p.category_id AND c.status=1 AND c.regulated=0
		JOIN mall_merchant m ON m.merchant_id=p.merchant_id AND m.status=1
		JOIN commerce_product_version v ON v.product_id=p.product_id AND v.content_version=p.published_version
		JOIN commerce_sku s ON s.product_id=v.product_id AND s.content_version=v.content_version AND s.sku_id=?
		LEFT JOIN commerce_sku_offer o ON o.product_id=s.product_id AND o.sku_code=s.sku_code
		WHERE p.product_id=? AND p.sale_status='ON_SHELF' AND COALESCE(o.disabled,0)=0 LIMIT 1`
	HGCommerceCartOneSQL    = `SELECT 1 FROM commerce_cart_item WHERE user_id=? AND product_id=? AND sku_id=?`
	HGCommerceCartCountSQL  = `SELECT COUNT(*) FROM commerce_cart_item WHERE user_id=?`
	HGCommerceCartUpsertSQL = `INSERT INTO commerce_cart_item(user_id,product_id,sku_id,quantity)
		VALUES(?,?,?,?) AS new_item ON DUPLICATE KEY UPDATE quantity=new_item.quantity`
	HGCommerceCartRemoveSQL   = `DELETE FROM commerce_cart_item WHERE user_id=? AND product_id=? AND sku_id=?`
	HGCommerceCartCheckoutSQL = `DELETE FROM commerce_cart_item WHERE user_id=? AND product_id=? AND sku_id=? AND quantity=?`
)
