-- 只建新表，不回填旧头像或提交任何删除。任务不使用外键，删除资产后仍保留文件定位。
CREATE TABLE media_removal_jobs (
  job_id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '单项资产回收任务主键',
  source VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '资源来源 new、旧商城图、旧 IM 或 retired_avatar',
  resource_id VARCHAR(80) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '来源内资源 ID；换下的头像使用已登记文件名',
  actor_id VARCHAR(64) NOT NULL COMMENT '受信管理员或头像上传者的业务 ID，不参与公开查询',
  storage_scope CHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '受信存储位置摘要，仅相同配置或本地目录的 worker 可领取',
  object_key VARCHAR(255) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '服务端验证过的原文件相对键',
  second_key VARCHAR(255) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '有封存副本时的第二个键；空字符串表示无第二件',
  phase ENUM('record','file') NOT NULL COMMENT 'record 待删登记；file 登记已提交删除、待回收文件',
  undo_until DATETIME(3) NULL COMMENT '管理预约撤销截止，毫秒、沿用 MySQL UTC 会话；换头像自动回收为空',
  execute_after DATETIME(3) NOT NULL COMMENT '最早领取、重试或租约恢复时间，毫秒、沿用 MySQL UTC 会话',
  lease_token BINARY(16) NULL COMMENT '随机租约令牌，空表示未领取，过期领取者不得更新任务',
  attempts SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '本阶段领取次数，上限 120，仅用于退避',
  PRIMARY KEY (job_id),
  UNIQUE KEY uk_media_removal_resource (source,resource_id),
  KEY idx_media_removal_due (storage_scope,execute_after,job_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='管理员预约删除及已登记旧头像的可恢复文件回收';

CREATE TABLE user_avatar_uploads (
  owner_id VARCHAR(64) NOT NULL COMMENT '通过本人头像上传接口写入的业务用户 ID，每人最多一条',
  file_name VARCHAR(80) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '最近一次成功提交的服务端本地文件名，不从资料 URL 推断',
  storage_scope CHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '写入该文件的本地存储位置摘要',
  PRIMARY KEY (owner_id),
  UNIQUE KEY uk_user_avatar_upload_file (file_name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='头像原件归属；与资料更新及旧原件回收任务同事务';
