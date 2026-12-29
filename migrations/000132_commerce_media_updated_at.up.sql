-- 历史图片没有更新时间，保留 NULL，避免迁移时间被当作商品图更新记录。
ALTER TABLE commerce_media
    ADD COLUMN updated_at TIMESTAMP(3) NULL DEFAULT NULL ON UPDATE CURRENT_TIMESTAMP(3)
    COMMENT '图片记录最近一次变更时间，UTC 时刻，毫秒精度；NULL 表示尚无更新记录，含迁移前的历史图片';
