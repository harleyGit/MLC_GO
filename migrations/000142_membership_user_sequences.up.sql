-- 独立索引窗口。历史流水 seq 为空，原主键和原业务唯一键继续有效。
-- 二级索引在线构建需扫描历史流水，部署前核对临时空间、复制延迟与元数据锁等待。
ALTER TABLE membership_exp_ledgers
    ADD UNIQUE KEY uk_membership_exp_user_seq (user_id,seq),
    ADD KEY idx_membership_exp_user_time (user_id,created_at,seq),
    ALGORITHM=INPLACE, LOCK=NONE;

-- 保留原订单队列排序，增加按用户稳定续扫的履约重试索引。
ALTER TABLE membership_order_fulfillment
    ADD KEY idx_membership_fulfillment_retry_user (status,next_attempt_at,user_id,order_id),
    ALGORITHM=INPLACE, LOCK=NONE;
