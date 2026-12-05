package SQLQueriesPackage

// 经营范围走商家唯一键，总名单不超过200；核验用 class 主键及递归树不相关的直属子节点索引。
const (
	HGCommerceShopCategoryPolicySQL     = `SELECT commerce_category_policy_version,commerce_category_allowlist FROM mall_merchant WHERE merchant_id=? AND status=1`
	HGCommerceShopCategoryPolicyLockSQL = HGCommerceShopCategoryPolicySQL + ` FOR UPDATE`
	HGCommerceShopCategorySaveSQL       = `UPDATE mall_merchant SET commerce_category_allowlist=?,commerce_category_policy_version=commerce_category_policy_version+1
		WHERE merchant_id=? AND commerce_category_policy_version=? AND status=1`
	HGCommerceShopCategoryCountSQL = `SELECT COUNT(*) FROM JSON_TABLE(?, '$[*]' COLUMNS(id VARCHAR(64) PATH '$')) src
		JOIN commerce_category c ON c.id=CONVERT(src.id USING ascii) COLLATE ascii_bin WHERE ` + hgCommerceCategoryLeafCheck
)
