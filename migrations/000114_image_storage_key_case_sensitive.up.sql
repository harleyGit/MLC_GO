-- Base62 图片键区分大小写。修改唯一索引列排序规则前，须在获准环境评估表重建、锁等待和发布窗口。
ALTER TABLE video_comment_images
    MODIFY COLUMN storage_key VARCHAR(512) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL;
