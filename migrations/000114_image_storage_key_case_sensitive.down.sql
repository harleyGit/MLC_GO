-- 回滚前须核对是否已有仅大小写不同的键；存在时旧唯一索引将拒绝回滚。
ALTER TABLE video_comment_images
    MODIFY COLUMN storage_key VARCHAR(512) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci NOT NULL;
