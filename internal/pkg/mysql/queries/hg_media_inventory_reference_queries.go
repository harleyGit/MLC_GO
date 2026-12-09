package SQLQueriesPackage

// 仅补查盘点实际返回的最多 50 个主键；调用方只能拼接同数量的参数占位符，不接受表名或 SQL 入参。
// 所有关联均为唯一键或以资源 ID 为首列的索引点查。空业务引用不等于已具备删除资格。
const (
	HGMediaInventoryNewReferenceSQL = `SELECT a.asset_id,CASE
	  WHEN EXISTS(SELECT 1 FROM media_asset_refs r WHERE r.asset_id=a.asset_id LIMIT 1) OR u.status='attached' THEN 'referenced'
	  WHEN u.asset_id IS NOT NULL THEN 'unreferenced' ELSE 'unknown' END
	  FROM media_assets a LEFT JOIN media_upload_sessions u ON u.asset_id=a.asset_id
	    AND u.owner_id=a.owner_id AND u.purpose=a.purpose AND u.object_key=a.object_key
	  WHERE a.asset_id IN (`
	HGMediaInventoryMallReferenceSQL = `SELECT CAST(id AS CHAR),CASE
	  WHEN product_id IS NOT NULL OR status IN (2,4) THEN 'referenced'
	  WHEN status IN (1,3) THEN 'unreferenced' ELSE 'unknown' END,(user_id=?)
	  FROM mall_product_image WHERE id IN (`
	HGMediaInventoryCommerceReferenceSQL = `SELECT CAST(id AS CHAR),CASE
	  WHEN product_id IS NOT NULL OR status=2 THEN 'referenced'
	  WHEN status IN (1,3) THEN 'unreferenced' ELSE 'unknown' END,(user_id=?)
	  FROM commerce_media WHERE id IN (`
	HGMediaInventoryCategoryReferenceSQL = `SELECT CAST(id AS CHAR),CASE
	  WHEN category_id IS NOT NULL OR status=2 THEN 'referenced'
	  WHEN status IN (1,3) THEN 'unreferenced' ELSE 'unknown' END,(user_id=?)
	  FROM commerce_category_media WHERE id IN (`
	HGMediaInventoryVideoReferenceSQL = `SELECT CAST(v.id AS CHAR),IF(EXISTS(
	  SELECT 1 FROM video_submissions s WHERE s.submission_id=v.submission_id LIMIT 1
	  ),'referenced','unknown') FROM video_files v WHERE v.id IN (`
	HGMediaInventoryIMReferenceSQL = `SELECT HEX(a.id),IF(EXISTS(
	  SELECT 1 FROM im_message_attachment r WHERE r.attachment_id=a.id LIMIT 1
	  ),'referenced','unreferenced'),(a.owner_id=?),
	  (a.state IN ('ready','deleted') AND a.immutable_key<>'' AND a.lease_token IS NULL
	    AND a.upload_expires_at<=NOW(3) AND a.next_check_at<=NOW(3))
	  FROM im_private_attachment a WHERE a.id IN (`
)

// HGMediaInventoryReferenceTail 封闭只含受控占位符的 IN 条件。
const HGMediaInventoryReferenceTail = `)`
