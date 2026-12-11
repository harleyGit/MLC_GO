-- 存在新编辑器写入时应保留列，避免降级后失去并发保护。
CREATE TEMPORARY TABLE hg_commerce_template_revision_down_guard (
    blocked BOOL NOT NULL COMMENT '存在受修订保护的模板时禁止降级',
    CHECK (blocked=0)
);
INSERT INTO hg_commerce_template_revision_down_guard
SELECT EXISTS(SELECT 1 FROM commerce_category_template WHERE draft_revision>0 LIMIT 1);
DROP TEMPORARY TABLE hg_commerce_template_revision_down_guard;
ALTER TABLE commerce_category_template DROP COLUMN draft_revision;
