CREATE TABLE commerce_sim_fulfillment (
    order_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '已从模拟卡入账的权威订单 ID，每单一个履约',
    merchant_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '下单时已核实的店铺业务 ID，店铺范围索引',
    state VARCHAR(24) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '履约状态，付款后从 WAIT_PACK 开始',
    ship_deadline DATETIME(3) NOT NULL COMMENT '应发货目标时间，UTC 毫秒',
    delivered_at DATETIME(3) DEFAULT NULL COMMENT '当前运单可信签收时间，UTC 毫秒；未签收为空',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '履约创建 UTC 时间，精度毫秒',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '最近履约变更 UTC 时间，精度毫秒',
    PRIMARY KEY (order_id),
    KEY idx_commerce_sim_fulfillment_shop (merchant_id,state,created_at,order_id),
    CONSTRAINT chk_commerce_sim_fulfillment CHECK (state IN ('WAIT_PACK','PACKED','PICKUP_REQUESTED','WAIT_PICKUP','PICKUP_FAILED','SHIPPING','DELIVERED'))
) ENGINE=InnoDB COMMENT='隔离支付成功后才产生的履约事实';
