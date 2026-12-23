package SQLQueriesPackage

// 仅由显式启用的隔离 debug 集成测试调用；所有删除都按本次随机业务 ID 或测试买家精确约束。
const (
	HGCommerceFixtureAdminSQL      = `INSERT INTO admin_user(user_id,name,nick_name,mobile,password,update_at) VALUES(?,'隔离商城管理员','隔离管理员',?,'fixture-only',UTC_TIMESTAMP(3))`
	HGCommerceFixtureAdminGrantSQL = `INSERT INTO iam_user_role_bindings(user_id,role_id,scope_type,scope_id,granted_by)
		SELECT ?,id,'global','',? FROM iam_roles WHERE role_code='super_admin' AND status=1`
	HGCommerceFixtureRemoveAdminSQL            = `DELETE FROM admin_user WHERE user_id=? AND mobile=?`
	HGCommerceFixtureRemoveAdminGrantSQL       = `DELETE FROM iam_user_role_bindings WHERE user_id=? AND granted_by=?`
	HGCommerceFixtureAttributeIDSQL            = `SELECT attribute_id FROM commerce_attribute WHERE code=?`
	HGCommerceFixtureGovernanceOutboxSQL       = `SELECT payload FROM outbox_event WHERE event_key=? AND topic=? ORDER BY id LIMIT 10`
	HGCommerceFixtureRemoveGovernanceOutboxSQL = `DELETE FROM outbox_event WHERE event_key=? AND topic=?`
	// 隔离 broker 验收专用：确认 dispatcher 不会认领任何非本次测试消息。
	HGCommerceFixtureOtherPendingOutboxSQL = `SELECT EXISTS(SELECT 1 FROM outbox_event
		WHERE status='pending' AND NOT (event_key=? AND topic=?) LIMIT 1)`
	HGCommerceFixtureGovernanceOutboxStateSQL = `SELECT COUNT(*) FROM outbox_event
		WHERE event_key=? AND topic=? AND status=? AND retry_count=?`
	HGCommerceFixtureDisableSkuOfferSQL        = `INSERT INTO commerce_sku_offer(product_id,sku_code,price_cent,disabled) VALUES(?,?,100,1)`
	HGCommerceFixtureRemoveAttributeOptionsSQL = `DELETE FROM commerce_attribute_option WHERE attribute_id=? AND LEFT(attribute_id,5)='ATTR_'`
	HGCommerceFixtureRemoveAttributeSQL        = `DELETE FROM commerce_attribute WHERE attribute_id=? AND LEFT(attribute_id,5)='ATTR_'`
	HGCommerceFixtureRemoveAdminAuditSQL       = `DELETE FROM iam_audit_logs WHERE actor_user_id=? AND target_id=?`
	HGCommerceFixtureUserSQL                   = `INSERT INTO users(user_id,user_name,password_hash,salt) VALUES(?,?,?,?)`
	HGCommerceFixtureMerchantSQL               = `INSERT INTO mall_merchant(merchant_id,user_id,shop_name,status) VALUES(?,?,?,1)`
	HGCommerceFixtureCategorySQL               = `INSERT INTO commerce_category(id,depth,name,status,regulated) VALUES(?,1,?,1,0)`
	HGCommerceFixtureProductSQL                = `INSERT INTO commerce_product(product_id,merchant_id,category_id,audit_status,sale_status,published_version) VALUES(?,?,?,'APPROVED','ON_SHELF',1)`
	HGCommerceFixtureVersionSQL                = `INSERT INTO commerce_product_version(product_id,content_version,title,images_json) VALUES(?,1,?,JSON_ARRAY())`
	HGCommerceFixtureSKUSQL                    = `INSERT INTO commerce_sku(sku_id,product_id,content_version,sku_code,specs_json,spec_hash,price_cent,initial_stock) VALUES(?,?,1,'BLACK',JSON_OBJECT(),UNHEX(SHA2('{}',256)),100,10)`
	HGCommerceFixtureSKUSpecsSQL               = `UPDATE commerce_sku SET specs_json=CAST(? AS JSON),spec_hash=UNHEX(SHA2(?,256)) WHERE sku_id=? AND product_id=?`
	HGCommerceFixtureStockSQL                  = `INSERT INTO commerce_inventory(product_id,sku_code,available) VALUES(?,'BLACK',10)`
	HGCommerceFixtureAddressSQL                = `INSERT INTO user_addresses(address_id,user_id,receiver_name,receiver_phone,region,province_code,city_code,detail_address) VALUES(?,?,?,?,?,?,?,?)`
	HGCommerceFixtureMediaSQL                  = `INSERT INTO commerce_media(user_id,image_url,storage_key,status) VALUES(?,?,?,1)`
	HGCommerceFixtureFindDraftSQL              = `SELECT product_id FROM commerce_publish_request WHERE merchant_id=? AND request_id=?`
	HGCommerceFixtureFindSKUSQL                = `SELECT sku_id FROM commerce_sku WHERE product_id=? AND content_version=1 AND sku_code='BLACK'`
	HGCommerceFixtureOrderIDsSQL               = `SELECT trade_order_id FROM commerce_order WHERE user_id=? ORDER BY id DESC LIMIT 20`
	HGCommerceFixtureOrderByRequestSQL         = `SELECT trade_order_id FROM commerce_order WHERE user_id=? AND request_id=?`
	HGCommerceFixtureStockReadSQL              = `SELECT available,reserved,sold FROM commerce_inventory WHERE product_id=? AND sku_code='BLACK'`
	HGCommerceFixtureStockAuditCountSQL        = `SELECT COUNT(*) FROM commerce_inventory_adjustment WHERE product_id=? AND actor_user_id=?`
	HGCommerceFixtureExpireOrderSQL            = `UPDATE commerce_order SET expire_at=UTC_TIMESTAMP(3)-INTERVAL 1 SECOND WHERE trade_order_id=? AND user_id=? AND status=1`
	HGCommerceFixtureRemoveReservationSQL      = `DELETE FROM commerce_inventory_reservation WHERE trade_order_id=?`
	HGCommerceFixtureRemoveSimEventSQL         = `DELETE FROM commerce_simulated_payment_event WHERE trade_order_id=?`
	HGCommerceFixtureRemoveSimRefundSQL        = `DELETE FROM refund_order WHERE trade_order_id=? AND user_id=? AND request_id=?`
	HGCommerceFixtureRemoveSimPaymentSQL       = `DELETE FROM payment_order WHERE trade_order_id=? AND user_id=? AND channel='SIMULATED'`
	HGCommerceFixtureRemoveOrderSQL            = `DELETE FROM commerce_order WHERE trade_order_id=? AND user_id=?`
	HGCommerceFixtureRemoveItemSQL             = `DELETE FROM trade_order_item WHERE trade_order_id=? AND user_id=?`
	HGCommerceFixtureRemoveTradeSQL            = `DELETE FROM trade_order WHERE trade_order_id=? AND user_id=?`
	HGCommerceFixtureRemoveAddressSQL          = `DELETE FROM user_addresses WHERE address_id=? AND user_id=?`
	HGCommerceFixtureRemoveStockSQL            = `DELETE FROM commerce_inventory WHERE product_id=? AND sku_code='BLACK'`
	HGCommerceFixtureRemoveStockAuditSQL       = `DELETE FROM commerce_inventory_adjustment WHERE product_id=? AND actor_user_id=?`
	HGCommerceFixtureRemoveSKUSQL              = `DELETE FROM commerce_sku WHERE product_id=?`
	HGCommerceFixtureRemoveVersionSQL          = `DELETE FROM commerce_product_version WHERE product_id=?`
	HGCommerceFixtureRemoveProductSQL          = `DELETE FROM commerce_product WHERE product_id=?`
	HGCommerceFixtureRemovePublishKeySQL       = `DELETE FROM commerce_publish_request WHERE merchant_id=? AND request_id=?`
	HGCommerceFixtureRemoveMediaSQL            = `DELETE FROM commerce_media WHERE user_id=? AND image_url=?`
	HGCommerceFixtureRemoveCategorySQL         = `DELETE FROM commerce_category WHERE id=?`
	HGCommerceFixtureRemoveMerchantSQL         = `DELETE FROM mall_merchant WHERE merchant_id=?`
	HGCommerceFixtureRemoveUserSQL             = `DELETE FROM users WHERE user_id=?`
	HGCommerceFixtureRemoveIdentitySQL         = `DELETE FROM commerce_sku_identity WHERE product_id=?`
	HGCommerceFixtureRemoveStockByProductSQL   = `DELETE FROM commerce_inventory WHERE product_id=?`
	HGCommerceFixtureRemoveTemplateSQL         = `DELETE FROM commerce_category_template WHERE category_id=?`
	HGCommerceFixtureRemoveOfferSQL            = `DELETE FROM commerce_sku_offer WHERE product_id=?`
	HGCommerceFixtureRemoveProjectionSQL       = `DELETE FROM commerce_product_projection WHERE product_id=?`
	HGCommerceFixtureRemoveBanSQL              = `DELETE FROM commerce_product_ban WHERE product_id=?`
	HGCommerceFixtureRemoveInboxSQL            = `DELETE FROM commerce_catalog_inbox WHERE product_id=?`
	HGCommerceFixtureRemoveCartSQL             = `DELETE FROM commerce_cart_item WHERE user_id=? AND product_id=?`
	HGCommerceFixtureRemovePlanSQL             = `DELETE FROM commerce_membership_plan WHERE merchant_id=? AND plan_id=?`
	HGCommerceFixtureRemoveMemberOrderSQL      = `DELETE FROM commerce_membership_order WHERE order_id=?`
	HGCommerceFixtureRemoveGrantSQL            = `DELETE FROM commerce_membership_grant WHERE order_id=? AND user_id=?`
	HGCommerceFixtureGroupOfferSQL             = `UPDATE commerce_sku SET group_price_cent=80 WHERE product_id=? AND sku_id=?`
	HGCommerceFixtureSearchSKUSQL              = `INSERT INTO commerce_sku(sku_id,product_id,content_version,sku_code,specs_json,spec_hash,price_cent,initial_stock,spec_pairs_json)
		VALUES(?,?,1,?,JSON_OBJECT(),UNHEX(SHA2(?,256)),100,10,CAST(? AS JSON))`
	HGCommerceFixtureExpireGroupSQL       = `UPDATE commerce_group SET expire_at=UTC_TIMESTAMP(3)-INTERVAL 1 SECOND WHERE group_id=? AND product_id=?`
	HGCommerceFixtureRemoveCheckoutSQL    = `DELETE FROM commerce_checkout WHERE order_id=? AND user_id=?`
	HGCommerceFixtureRemoveLivePaymentSQL = `DELETE FROM payment_order WHERE trade_order_id=? AND user_id=? AND payment_type='HOSTED'`
	HGCommerceFixtureRemoveLiveRefundSQL  = `DELETE FROM refund_order WHERE trade_order_id=? AND user_id=? AND request_id=CONCAT('live-refund:',trade_order_id)`
	HGCommerceFixtureRemoveGroupsSQL      = `DELETE FROM commerce_group WHERE product_id=?`
)
