-- 沿用类目模板表。人工草稿与已发布源模板保持原样；合成快照由商品事务按指纹去重复用。
ALTER TABLE commerce_category_template
    ADD COLUMN effective_hash BINARY(32) DEFAULT NULL COMMENT '继承编译快照的 SHA-256；NULL 表示运维维护的源模板',
    ADD UNIQUE KEY uk_commerce_template_effective (category_id,product_type,effective_hash),
    ADD KEY idx_commerce_template_source (category_id,product_type,effective_hash,published,version);
