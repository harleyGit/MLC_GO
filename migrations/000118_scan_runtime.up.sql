ALTER TABLE scan_inputs MODIFY COLUMN state VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL
    COMMENT 'uploading 预留未发布、ready 可用、deleting 撤销中、deleted 已清理';

CREATE TABLE scan_workers (
    worker_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '通过自检的调度器进程 UUID',
    pipeline VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '隔离引擎可执行的扫描配方版本',
    capabilities JSON NOT NULL COMMENT '仅保存可用格式、OpenCV 版本和 OCR 能力，不含作业 ID 或文档数据',
    expires_at DATETIME(3) NOT NULL COMMENT 'UTC 就绪心跳到期时间，毫秒精度',
    PRIMARY KEY (worker_id),
    KEY idx_scan_worker_alive (pipeline, expires_at, worker_id),
    KEY idx_scan_worker_expiry (expires_at, worker_id)
) ENGINE=InnoDB COMMENT='扫描隔离引擎自检后的短期可用状态';

CREATE TABLE scan_daily_quota (
    day_utc DATE NOT NULL COMMENT '扫描日额度的 UTC 日期',
    owner_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '登录用户 ID，用于本人资源额度',
    jobs SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '当日成功提交的非重复作业数',
    upload_bytes BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '当日成功提交的本人非重复输入字节数',
    PRIMARY KEY (day_utc, owner_id)
) ENGINE=InnoDB COMMENT='扫描日额度，随作业或输入元数据事务扣减，幂等重放不额外扣减';
