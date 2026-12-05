CREATE TABLE commerce_catalog_inbox (
    product_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '按商品聚合的消费水位，最多每商品一行',
    last_version BIGINT UNSIGNED NOT NULL COMMENT '最后处理的提交版本，重复投递与旧版本不再回写',
    event_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '该版本的事件 ID，用于诊断同版本异常事件',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '最近处理时间，UTC 毫秒',
    PRIMARY KEY (product_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='商品 Kafka 投影消费幂等水位';

CREATE TABLE commerce_product_ban (
    product_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '封禁商品的唯一业务 ID；不影响历史订单',
    actor_user_id VARCHAR(255) NOT NULL COMMENT '有平台审核权限的执行用户',
    reason VARCHAR(256) NOT NULL COMMENT '经人工填写的封禁原因，消费者不可见',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '平台执行时间，UTC 毫秒',
    PRIMARY KEY (product_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='平台商品封禁审计，仅允许通过受控接口写入';
