package SQLQueriesPackage

// 按来源表 PRIMARY(id) 和本人身份点查/删除单行。状态 0 上传未完成，3 不能由盘点开始预约；
// 已预约的任务阻断商城原件读取，若并发业务只推进到状态 3，仍由预约任务按期删除原资产行。
// 商品、审核快照和类目直接保存的 URL 保留。
const (
	HGMediaLegacyMallImageLockSQL = `SELECT image_url,storage_key FROM mall_product_image
	  WHERE id=? AND user_id=? AND status IN (1,2,4) FOR UPDATE`
	HGMediaLegacyMallImageRemoveSQL = `DELETE FROM mall_product_image
	  WHERE id=? AND user_id=? AND status IN (1,2,3,4) AND storage_key=? AND image_url=?`
	HGMediaLegacyCommerceImageLockSQL = `SELECT image_url,storage_key FROM commerce_media
	  WHERE id=? AND user_id=? AND status IN (1,2) FOR UPDATE`
	HGMediaLegacyCommerceImageRemoveSQL = `DELETE FROM commerce_media
	  WHERE id=? AND user_id=? AND status IN (1,2,3) AND storage_key=? AND image_url=?`
	HGMediaLegacyCategoryImageLockSQL = `SELECT image_url,storage_key FROM commerce_category_media
	  WHERE id=? AND user_id=? AND status IN (1,2) FOR UPDATE`
	HGMediaLegacyCategoryImageRemoveSQL = `DELETE FROM commerce_category_media
	  WHERE id=? AND user_id=? AND status IN (1,2,3) AND storage_key=? AND image_url=?`
)
