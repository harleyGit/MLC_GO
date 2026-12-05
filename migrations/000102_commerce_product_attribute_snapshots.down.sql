-- 商品使用新增快照后拒绝回退，避免历史选择或筛选数据丢失。
CREATE TEMPORARY TABLE hg_commerce_0102_down_guard (
    blocked TINYINT NOT NULL COMMENT '1商品已使用私有规格或属性筛选快照，不能移除',
    CHECK (blocked=0)
);
INSERT INTO hg_commerce_0102_down_guard VALUES (
    EXISTS(SELECT 1 FROM commerce_product_version
        WHERE custom_specs_json IS NOT NULL OR attribute_filter_pairs_json IS NOT NULL LIMIT 1)
    OR EXISTS(SELECT 1 FROM commerce_sku WHERE filter_pairs_json IS NOT NULL LIMIT 1));
DROP TEMPORARY TABLE hg_commerce_0102_down_guard;
ALTER TABLE commerce_sku DROP COLUMN filter_pairs_json;
ALTER TABLE commerce_product_version
    DROP COLUMN attribute_filter_pairs_json,
    DROP COLUMN custom_specs_json;
