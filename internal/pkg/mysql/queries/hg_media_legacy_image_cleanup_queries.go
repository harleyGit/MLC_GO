package SQLQueriesPackage

// 按来源表 PRIMARY(id) 与本人身份锁定单行。状态 3 沿用业务的清理占位，阻止状态 1 的挂接；
// 结束只清除仍处于该状态且原对象键未变的无引用行。文件 I/O 在两个短事务之间。
const (
	HGMediaLegacyMallImageLockSQL = `SELECT image_url,storage_key,status FROM mall_product_image
	  WHERE id=? AND user_id=? AND product_id IS NULL AND status IN (1,3) FOR UPDATE`
	HGMediaLegacyMallImageClaimSQL = `UPDATE mall_product_image SET status=3
	  WHERE id=? AND user_id=? AND product_id IS NULL AND status=1`
	HGMediaLegacyMallImageFinishSQL = `DELETE FROM mall_product_image
	  WHERE id=? AND user_id=? AND product_id IS NULL AND status=3 AND storage_key=?`
	HGMediaLegacyCommerceImageLockSQL = `SELECT image_url,storage_key,status FROM commerce_media
	  WHERE id=? AND user_id=? AND product_id IS NULL AND status IN (1,3) FOR UPDATE`
	HGMediaLegacyCommerceImageClaimSQL = `UPDATE commerce_media SET status=3
	  WHERE id=? AND user_id=? AND product_id IS NULL AND status=1`
	HGMediaLegacyCommerceImageFinishSQL = `DELETE FROM commerce_media
	  WHERE id=? AND user_id=? AND product_id IS NULL AND status=3 AND storage_key=?`
	HGMediaLegacyCategoryImageLockSQL = `SELECT image_url,storage_key,status FROM commerce_category_media
	  WHERE id=? AND user_id=? AND category_id IS NULL AND status IN (1,3) FOR UPDATE`
	HGMediaLegacyCategoryImageClaimSQL = `UPDATE commerce_category_media SET status=3
	  WHERE id=? AND user_id=? AND category_id IS NULL AND status=1`
	HGMediaLegacyCategoryImageFinishSQL = `DELETE FROM commerce_category_media
	  WHERE id=? AND user_id=? AND category_id IS NULL AND status=3 AND storage_key=?`
)
