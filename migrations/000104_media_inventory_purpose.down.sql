-- 先回滚依赖场景过滤索引的服务代码，再删除本次新增的二级索引。
ALTER TABLE media_assets
  DROP KEY idx_media_inventory_purpose,
  DROP KEY idx_media_inventory_purpose_kind,
  ALGORITHM=INPLACE,
  LOCK=NONE;
