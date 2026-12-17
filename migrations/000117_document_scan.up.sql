CREATE TABLE scan_inputs (
    owner_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '登录身份的用户 ID；与媒体用户标识同类型',
    input_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '本人空间内的上传 UUID',
    asset_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL COMMENT '隔离私有原件 ID；物理清理确认后置空',
    sha256 BINARY(32) NOT NULL COMMENT '原件内容 SHA-256 的 32 字节，仅用于上传重试校验',
    mime VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '经流式探测的实际媒体类型',
    bytes BIGINT UNSIGNED NOT NULL COMMENT '原件实际字节数',
    state VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'ready、deleting 或 deleted；已撤销时禁止读取',
    expires_at DATETIME(3) NOT NULL COMMENT 'UTC 到期时间，精度毫秒',
    created_at DATETIME(3) NOT NULL COMMENT 'UTC 首次上传时间，精度毫秒',
    PRIMARY KEY (owner_id, input_id),
    UNIQUE KEY uk_scan_input_asset (asset_id),
    KEY idx_scan_input_expiry (state, expires_at, owner_id, input_id)
) ENGINE=InnoDB COMMENT='本人短期扫描原件的索引，禁止作为公开媒体盘点来源';

CREATE TABLE scan_jobs (
    job_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '服务端生成的任务 UUID',
    owner_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '登录身份的用户 ID',
    idempotency_key VARCHAR(128) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '用户空间内的任务幂等键',
    request_hash BINARY(32) NOT NULL COMMENT '类型化请求快照的 SHA-256 原始字节',
    spec_json JSON DEFAULT NULL COMMENT '不可变任务参数和选页顺序；作业撤销时清空',
    operation VARCHAR(12) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'inspect、convert 或 render',
    pipeline VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '扫描配方版本，首期 scan-v1',
    state VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'queued、running、succeeded、failed、cancelled、deleting 或 deleted',
    attempt TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '已领取次数，首领为 1，最多 3',
    lease_token CHAR(36) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL COMMENT '当前一次领取的随机令牌，非 running 时为空',
    lease_until DATETIME(3) DEFAULT NULL COMMENT 'UTC 租约截止时间（毫秒）；非 running 时为空',
    available_at DATETIME(3) NOT NULL COMMENT 'UTC 可领取时间，精度毫秒',
    progress TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '整数百分比 0–100',
    result_asset_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL COMMENT '隔离私有结果 ID，未成功或物理清理完成时为空',
    result_mime VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL COMMENT '成功后的实际输出类型',
    result_bytes BIGINT UNSIGNED DEFAULT NULL COMMENT '未压缩 HTTP 实体的字节数，未成功时为空',
    result_sha256 BINARY(32) DEFAULT NULL COMMENT '未压缩实体的 SHA-256 原始字节，未成功时为空',
    error_key VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL COMMENT '固定失败类别，禁止写入底层异常',
    failed_page TINYINT UNSIGNED DEFAULT NULL COMMENT '失败的选中页序号（1 起计），非页相关错误为空',
    expires_at DATETIME(3) NOT NULL COMMENT 'UTC 任务最迟可用时间，精度毫秒，不晚于最早输入过期时间',
    created_at DATETIME(3) NOT NULL COMMENT 'UTC 任务受理时间，精度毫秒',
    updated_at DATETIME(3) NOT NULL COMMENT 'UTC 状态最后更新时间，精度毫秒',
    PRIMARY KEY (job_id),
    UNIQUE KEY uk_scan_job_owner_key (owner_id, idempotency_key),
    UNIQUE KEY uk_scan_job_owner_id (owner_id, job_id),
    UNIQUE KEY uk_scan_job_result_asset (result_asset_id),
    KEY idx_scan_job_queue (state, available_at, job_id),
    KEY idx_scan_job_lease (state, lease_until, job_id),
    KEY idx_scan_job_expiry (state, expires_at, job_id),
    KEY idx_scan_job_owner_created (owner_id, created_at, job_id)
) ENGINE=InnoDB COMMENT='扫描作业短期快照、幂等和租约记录，不保存二进制文档';

CREATE TABLE scan_job_inputs (
    owner_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '输入和作业共同所属的登录身份',
    job_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '作业 UUID',
    input_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '去重后的单个原件 UUID，具体页码保存在快照',
    PRIMARY KEY (owner_id, job_id, input_id),
    KEY idx_scan_jobs_by_input (owner_id, input_id, job_id),
    CONSTRAINT fk_scan_job_ref_job FOREIGN KEY (owner_id, job_id) REFERENCES scan_jobs (owner_id, job_id),
    CONSTRAINT fk_scan_job_ref_input FOREIGN KEY (owner_id, input_id) REFERENCES scan_inputs (owner_id, input_id)
) ENGINE=InnoDB COMMENT='本人原件与本人作业的引用，供原件删除时限量撤销';

CREATE TABLE scan_cleanup (
    asset_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '待清理的服务端私有对象 UUID，不是可访问的存储路径',
    purpose VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'scan_source 或 scan_result',
    reason VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'staging 预登记或 revoked 用户删除及过期清理',
    state VARCHAR(8) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'waiting、running 或 failed；失败对象不进入下载路径',
    attempt SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '已领取的清理次数；达到自动重试上限后保留供排查',
    available_at DATETIME(3) NOT NULL COMMENT 'UTC 可领取时间，精度毫秒',
    lease_token CHAR(36) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL COMMENT '当前清理租约 UUID，waiting 时为空',
    lease_until DATETIME(3) DEFAULT NULL COMMENT 'UTC 清理租约过期时间，精度毫秒',
    PRIMARY KEY (asset_id),
    KEY idx_scan_cleanup_ready (state, available_at, asset_id),
    KEY idx_scan_cleanup_lease (state, lease_until, asset_id)
) ENGINE=InnoDB COMMENT='扫描专用私有对象的预登记、补偿和撤销回收队列';
