-- 保留新类目及其历史引用。旧版本不认识「仅导航」，不能让保留的节点变成可发布类目。
-- 先检查全部前提，再执行持久 DDL；需停写，避免预检和 DDL 间夹入新数据。
CREATE TEMPORARY TABLE hg_commerce_0099_down_guard (
    blocked TINYINT NOT NULL COMMENT '1已有四五级、普通仅导航节点或经营配置，不允许回退',
    CHECK (blocked=0)
);
INSERT INTO hg_commerce_0099_down_guard VALUES (
    EXISTS(SELECT 1 FROM commerce_category WHERE depth>3 LIMIT 1) OR
    EXISTS(SELECT 1 FROM commerce_category WHERE status=1 AND regulated=0 AND publish_enabled=0 LIMIT 1) OR
    EXISTS(SELECT 1 FROM mall_merchant WHERE commerce_category_allowlist IS NOT NULL OR commerce_category_policy_version<>0 LIMIT 1));
DROP TEMPORARY TABLE hg_commerce_0099_down_guard;
-- 旧二进制不识别 publish_enabled；仅可在关闭商城发布流量的隔离环境执行本 schema 回退。
ALTER TABLE mall_merchant
    DROP CHECK chk_mall_merchant_commerce_categories,
    DROP COLUMN commerce_category_allowlist,
    DROP COLUMN commerce_category_policy_version;
ALTER TABLE commerce_category
    DROP CHECK chk_commerce_category_depth,
    MODIFY COLUMN depth TINYINT UNSIGNED NOT NULL COMMENT '层级，1-3',
    ADD CONSTRAINT chk_commerce_category_depth CHECK (depth BETWEEN 1 AND 3),
    DROP CHECK chk_commerce_category_publish,
    DROP COLUMN publish_enabled;
