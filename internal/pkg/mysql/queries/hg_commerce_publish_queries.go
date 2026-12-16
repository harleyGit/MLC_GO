package SQLQueriesPackage

const (
	// 工作稿按店铺和商品点查，未创建商品时每店只有一个槽；编辑时同时持有商品行锁。
	HGCommerceWorkspaceReadSQL   = `SELECT revision,base_version,sections FROM commerce_publish_workspace WHERE merchant_id=? AND draft_key=?`
	HGCommerceWorkspaceCreateSQL = `INSERT INTO commerce_publish_workspace(merchant_id,draft_key,revision,base_version,sections)
		VALUES(?,?,1,?,CAST(? AS JSON))`
	HGCommerceWorkspaceWriteSQL = `UPDATE commerce_publish_workspace
		SET sections=CAST(? AS JSON),base_version=?,revision=revision+1
		WHERE merchant_id=? AND draft_key=? AND revision=?`
	HGCommerceWorkspaceClearSQL = `UPDATE commerce_publish_workspace SET revision=revision+1,sections=JSON_OBJECT()
		WHERE merchant_id=? AND draft_key=? AND revision=?`
	// 商品行锁内以唯一命令键读取/登记，状态并发与回执不跨事务。
	HGCommercePublicationReceiptSQL     = `SELECT expected_version FROM commerce_publication_receipt WHERE product_id=? AND operation=? AND request_key=?`
	HGCommercePublicationReceiptSaveSQL = `INSERT INTO commerce_publication_receipt(product_id,operation,request_key,expected_version) VALUES(?,?,?,?)`
	// 展示元数据只写刚创建的内容版本，同一事务锁定商品并绑定已授权资源。
	HGCommercePresentationWriteSQL     = `UPDATE commerce_product_version SET presentation_json=? WHERE product_id=? AND content_version=?`
	HGCommercePresentationReadSQL      = `SELECT presentation_json FROM commerce_product_version WHERE product_id=? AND content_version=?`
	HGCommercePresentationSelectionSQL = `SELECT JSON_EXTRACT(presentation_json,'$.defaultSkuId'),
		JSON_EXTRACT(presentation_json,'$.specImages'),JSON_EXTRACT(presentation_json,'$.media')
		FROM commerce_product_version WHERE product_id=? AND content_version=?`
	// 详情装修延迟读；只有请求中的内容版本仍对外可见时才返回。
	HGCommercePublicPresentationSQL = `SELECT v.presentation_json FROM commerce_product p
		JOIN commerce_product_version v ON v.product_id=p.product_id AND v.content_version=p.published_version
		JOIN commerce_category c ON c.id=p.category_id AND c.status=1 AND c.regulated=0
		JOIN mall_merchant m ON m.merchant_id=p.merchant_id AND m.status=1
		WHERE p.product_id=? AND p.published_version=? AND p.sale_status='ON_SHELF'`
	// 稿件业务 ID 及第一分 P 点查；只复用本人已经完成、公开发布的短 MP4。
	HGCommerceOwnProductVideoSQL = `SELECT vf.file_path FROM video_submissions vs JOIN video_files vf
		ON vf.submission_id=vs.submission_id AND vf.user_id=vs.user_id
		WHERE vs.submission_id=? AND vs.user_id=? AND vs.status='published' AND vs.visibility='public' AND vf.part_number=1
		AND vf.upload_status='completed' AND vf.mime_type='video/mp4' AND vf.file_size BETWEEN 1 AND 104857600
		AND vf.duration BETWEEN 5 AND 60 AND vf.file_path<>'' LIMIT 1`
	// 播放时再次检查商品发布指针及视频的可见状态；不使用详情缓存判断视频权限。
	HGCommerceProductVideoReferenceSQL = `SELECT JSON_UNQUOTE(JSON_EXTRACT(v.presentation_json,'$.videoSubmissionId')),m.user_id
		FROM commerce_product p JOIN commerce_product_version v ON v.product_id=p.product_id AND v.content_version=p.published_version
		JOIN mall_merchant m ON m.merchant_id=p.merchant_id AND m.status=1
		JOIN commerce_category c ON c.id=p.category_id AND c.status=1 AND c.regulated=0
		WHERE p.product_id=? AND p.published_version=? AND p.sale_status='ON_SHELF'`
	// 先批量绑定已准备资源，再以哈希和原地址精确匹配授权结果，避免图片数量放大 SQL 往返。
	HGCommerceBindPresentationMediaSQL = `UPDATE commerce_media
		JOIN JSON_TABLE(?, '$[*]' COLUMNS(url VARCHAR(1024) PATH '$')) ref
		ON commerce_media.image_hash=UNHEX(SHA2(ref.url,256)) AND BINARY commerce_media.image_url=BINARY ref.url
		SET commerce_media.product_id=?,commerce_media.status=2,commerce_media.image_meta=COALESCE(commerce_media.image_meta,JSON_OBJECT())
		WHERE commerce_media.user_id=? AND ((commerce_media.status=1 AND commerce_media.product_id IS NULL)
		OR (commerce_media.status=2 AND commerce_media.product_id=?))` + hgCommerceMediaNotReservedSQL
	HGCommercePresentationMediaSQL = `SELECT commerce_media.image_url,commerce_media.image_meta
		FROM JSON_TABLE(?, '$[*]' COLUMNS(url VARCHAR(1024) PATH '$')) ref JOIN commerce_media
		ON commerce_media.image_hash=UNHEX(SHA2(ref.url,256)) AND BINARY commerce_media.image_url=BINARY ref.url
		WHERE commerce_media.user_id=? AND commerce_media.product_id=? AND commerce_media.status=2` + hgCommerceMediaNotReservedSQL
	// 预检只读同一批授权资源，最多 100 个唯一 URL；最终保存仍在事务内重新绑定和验证。
	HGCommerceValidatePresentationMediaSQL = `SELECT COUNT(*) FROM JSON_TABLE(?, '$[*]' COLUMNS(url VARCHAR(1024) PATH '$')) ref JOIN commerce_media
		ON commerce_media.image_hash=UNHEX(SHA2(ref.url,256)) AND BINARY commerce_media.image_url=BINARY ref.url
		WHERE commerce_media.user_id=? AND ((commerce_media.status=1 AND commerce_media.product_id IS NULL)
		OR (commerce_media.status=2 AND commerce_media.product_id=?))` + hgCommerceMediaNotReservedSQL
	// 在已批准店铺额度锁内登记原图及派生对象，所有对象落库后才标记 ready。
	HGCommerceReserveProductImageSQL = `INSERT INTO commerce_media(user_id,image_url,storage_key,status,image_meta) VALUES(?,?,?,0,?)`
	HGCommerceAbandonProductImageSQL = `UPDATE commerce_media SET status=3
		WHERE image_hash=UNHEX(SHA2(?,256)) AND image_url=? AND user_id=? AND status=0`
	// 用唯一 URL 哈希定位失败的原图预占；原子移出发生冲突的派生键，避免后续清理误删已有对象。
	HGCommerceAbandonVariantCollisionSQL = `UPDATE commerce_media SET status=3,image_meta=?
		WHERE image_hash=UNHEX(SHA2(?,256)) AND image_url=? AND user_id=? AND status=0`
	// 新工作台兼容 50 张详情图和 10 张轮播图，仍使用用户及 ID 的复合索引。
	HGCommerceWorkspaceUnusedImagesSQL = `SELECT image_url FROM commerce_media WHERE user_id=? AND status IN (1,3) ORDER BY id DESC LIMIT 100`
	HGCommerceWorkspaceImageQuotaSQL   = `SELECT COUNT(*) FROM commerce_media WHERE user_id=? AND status IN (0,1,3)`
)
