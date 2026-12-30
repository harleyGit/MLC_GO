CREATE TABLE membership_order_growth (
    order_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '完成的实物订单稳定标识，与原统一订单一致',
    user_id VARCHAR(255) NOT NULL COMMENT '结算时锁定的权威买家身份',
    completion_cent BIGINT UNSIGNED NOT NULL COMMENT '确认收货时扣除已退款后的整数人民币分',
    net_cent BIGINT UNSIGNED NOT NULL COMMENT '当前扣除退款后的整数人民币分，只减不增',
    completed_at DATETIME(3) NOT NULL COMMENT '订单确认收货的 UTC 毫秒时刻，确定原奖励时区和规则',
    source_version BIGINT UNSIGNED NOT NULL COMMENT '最新完成或退款的原订单版本',
    changed_at DATETIME(3) NOT NULL COMMENT '最新权威完成或退款的 UTC 毫秒时刻',
    processed_version BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '成长处理已经覆盖的原订单版本，0 表示未处理',
    remaining_exp BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '原订单仍保留的整数 EXP，退款后减少',
    PRIMARY KEY (order_id),
    CONSTRAINT chk_membership_order_growth CHECK (net_cent <= completion_cent AND source_version > 0 AND processed_version <= source_version)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='与订单事务同库的成长事实，消费不依赖消息到达顺序';
