-- 历史快照与旧客户端草稿保留修订号 0；首个编辑器保存开启逐次修订。
ALTER TABLE commerce_category_template
    ADD COLUMN draft_revision INT UNSIGNED NOT NULL DEFAULT 0
        COMMENT '模板草稿的写入乐观锁；0为旧协议，发布后保留最终修订号';
