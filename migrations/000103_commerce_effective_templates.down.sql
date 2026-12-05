-- 继承快照是历史商品的校验依据；已有合成快照时不允许直接退回旧结构。
CREATE TEMPORARY TABLE hg_commerce_0103_down_guard (
    blocked TINYINT NOT NULL COMMENT '1存在已固定的合成模板，拒绝回退',
    CHECK (blocked=0)
);
INSERT INTO hg_commerce_0103_down_guard VALUES (
    EXISTS(SELECT 1 FROM commerce_category_template WHERE effective_hash IS NOT NULL LIMIT 1));
DROP TEMPORARY TABLE hg_commerce_0103_down_guard;
ALTER TABLE commerce_category_template
    DROP INDEX idx_commerce_template_source,
    DROP INDEX uk_commerce_template_effective,
    DROP COLUMN effective_hash;
