-- 只移除本次种子，且已有任何商品引用或管理员编译模板时拒绝回退；不删除原有模板。
CREATE TEMPORARY TABLE hg_commerce_0101_down_guard (
    blocked TINYINT NOT NULL COMMENT '1存在运维规则或商品引用种子，不能回退',
    CHECK (blocked=0)
);
INSERT INTO hg_commerce_0101_down_guard VALUES (
    EXISTS(SELECT 1 FROM commerce_category_template WHERE rules IS NOT NULL AND created_by<>'migration-000101' LIMIT 1)
    OR EXISTS(SELECT 1 FROM commerce_category_template t
        JOIN commerce_product_version v ON v.category_id=t.category_id AND v.template_version=t.version AND v.product_type=t.product_type
        WHERE t.created_by='migration-000101' AND t.version=2 LIMIT 1));
DROP TEMPORARY TABLE hg_commerce_0101_down_guard;
DELETE FROM commerce_category_template WHERE created_by='migration-000101' AND version=2 AND rules IS NOT NULL;
ALTER TABLE commerce_category_template
    DROP COLUMN rules,
    DROP COLUMN published_by;
