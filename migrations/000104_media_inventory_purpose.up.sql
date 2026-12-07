-- 为管理端场景游标新增二级索引；不更新资产数据、不改 ACL，也不搬迁现有文件。
-- 发布前在获准环境核对磁盘、元数据锁和复制延迟；不支持在线建索引时失败，不回退到阻塞写入。
ALTER TABLE media_assets
  ADD KEY idx_media_inventory_purpose (purpose, asset_id),
  ADD KEY idx_media_inventory_purpose_kind (purpose, media_kind, asset_id),
  ALGORITHM=INPLACE,
  LOCK=NONE;
