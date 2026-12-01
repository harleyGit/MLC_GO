CREATE TABLE media_scenes (
  purpose VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL PRIMARY KEY COMMENT '与媒体资产兼容且不可更名或复用的场景标识',
  module VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '受控模块编码；创建后不可修改',
  name VARCHAR(128) NOT NULL COMMENT '客户端场景显示名称',
  bucket VARCHAR(128) NOT NULL COMMENT '规划目标桶，由服务端设置；不改变现有隔离上传',
  object_prefix VARCHAR(255) NOT NULL COMMENT '规划目标对象前缀，由服务端设置',
  allowed_mimes JSON NOT NULL COMMENT '非空 MIME 白名单数组，受审核能力限制',
  max_size BIGINT UNSIGNED NOT NULL COMMENT '单文件上限，单位字节',
  visibility VARCHAR(16) NOT NULL DEFAULT 'private' COMMENT '规划可见性 public/private；不直接授权访问',
  replaceable BOOLEAN NOT NULL DEFAULT FALSE COMMENT '规划是否允许业务替换；不替代业务鉴权',
  multipart BOOLEAN NOT NULL DEFAULT FALSE COMMENT '是否已启用分片上传；当前不支持',
  require_audit BOOLEAN NOT NULL DEFAULT TRUE COMMENT '是否必须审核；当前始终为真',
  delete_grace_seconds INT UNSIGNED NOT NULL DEFAULT 86400 COMMENT '规划的解绑保护期，单位秒；不改变现有回收',
  enabled BOOLEAN NOT NULL DEFAULT TRUE COMMENT '是否允许按此场景申请新上传',
  config_version BIGINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '乐观锁版本，更新或删除时递增',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '创建时间，数据库会话时区，毫秒',
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '修改时间，数据库会话时区，毫秒',
  deleted_at DATETIME(3) DEFAULT NULL COMMENT '逻辑删除时间，数据库会话时区，毫秒；空表示未删除',
  KEY idx_media_scene_live (deleted_at,purpose),
  KEY idx_media_scene_module (module,deleted_at,purpose),
  KEY idx_media_scene_enabled (enabled,deleted_at,purpose)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='媒体业务场景配置及历史标识保留';

START TRANSACTION;
-- 仅导入 React 文件管理当前提供的十个场景，类型与上限沿用该页面。
INSERT INTO media_scenes(purpose,module,name,bucket,object_prefix,allowed_mimes,max_size,visibility,replaceable) VALUES
('user_avatar','user','本人头像（图片）','mlc-public','user/avatar',JSON_ARRAY('image/jpeg','image/png','image/webp'),10485760,'public',TRUE),
('user_cover','user','本人封面（图片）','mlc-public','user/cover',JSON_ARRAY('image/jpeg','image/png','image/webp'),10485760,'public',TRUE),
('product_main','shop','商品主图（图片）','mlc-public','shop/product/main',JSON_ARRAY('image/jpeg','image/png','image/webp'),10485760,'public',TRUE),
('product_detail','shop','商品详情图（图片）','mlc-public','shop/product/detail',JSON_ARRAY('image/jpeg','image/png','image/webp'),10485760,'public',TRUE),
('product_sku','shop','商品 SKU 图（图片）','mlc-public','shop/product/sku',JSON_ARRAY('image/jpeg','image/png','image/webp'),10485760,'public',TRUE),
('shop_logo','shop','店铺标识（图片）','mlc-public','shop/logo',JSON_ARRAY('image/jpeg','image/png','image/webp'),10485760,'public',TRUE),
('video_cover','video','视频封面（图片）','mlc-public','video/cover',JSON_ARRAY('image/jpeg','image/png','image/webp'),10485760,'public',TRUE),
('video_source','video','视频源文件（≤50MB）','mlc-video','source',JSON_ARRAY('video/mp4','video/quicktime'),52428800,'private',TRUE),
('support_evidence','support','客服凭证（图片/视频/PDF，≤20MB）','mlc-private','support/evidence',JSON_ARRAY('image/jpeg','image/png','image/webp','video/mp4','application/pdf'),20971520,'private',FALSE),
('marketing_poster','marketing','营销海报（图片）','mlc-public','marketing/poster',JSON_ARRAY('image/jpeg','image/png','image/webp'),10485760,'public',TRUE);
INSERT INTO iam_permissions(permission_code,description) VALUES
('media:scene:read','查看文件场景配置'),('media:scene:write','创建、编辑和停用文件场景配置');
INSERT INTO iam_role_permissions(role_id,permission_id)
SELECT r.id,p.id FROM iam_roles r JOIN iam_permissions p ON p.permission_code IN ('media:scene:read','media:scene:write')
WHERE r.role_code='super_admin' AND r.status=1;
UPDATE iam_policy_revision SET revision=revision+1 WHERE id=1;
COMMIT;
