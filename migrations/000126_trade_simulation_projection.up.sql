CREATE TABLE commerce_sim_projection (
    order_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '模拟订单聚合 ID，点查投影版本',
    order_version BIGINT UNSIGNED NOT NULL COMMENT '最近消费确认的权威版本，不随旧消息回退',
    state VARCHAR(24) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '确认时读取 MySQL 的订单主状态，仅供状态投影',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '最近投影推进 UTC 时间，毫秒精度',
    PRIMARY KEY (order_id),
    CONSTRAINT chk_commerce_sim_projection_version CHECK (order_version>0)
) ENGINE=InnoDB COMMENT='可重建的模拟订单状态投影，不承诺资金或库存结果';
