ALTER TABLE commerce_sim_fulfillment
    ADD COLUMN auto_confirm_at DATETIME(3) DEFAULT NULL COMMENT '本次可信签收按配置计算的自动确认 UTC 时间，毫秒精度，历史已签收记录缺省七天',
    ADD COLUMN receipt_retry_at DATETIME(3) DEFAULT NULL COMMENT '处理失败后避免阻塞队首的再试 UTC 时间，毫秒精度；首次为空',
    ADD COLUMN receipt_confirmed_at DATETIME(3) DEFAULT NULL COMMENT '买家或系统实际确认的 UTC 时间，毫秒精度；未完成为空',
    ADD COLUMN receipt_due_at DATETIME(3) GENERATED ALWAYS AS (
        CASE WHEN state='DELIVERED' AND refund_blocked=FALSE AND receipt_confirmed_at IS NULL
             THEN GREATEST(COALESCE(auto_confirm_at,delivered_at+INTERVAL 7 DAY),
                           COALESCE(receipt_retry_at,delivered_at))
        END
    ) VIRTUAL COMMENT '待自动确认扫描键，售后冻结、未签收或已确认均为空，无需回填历史',
    ADD KEY idx_commerce_sim_receipt_due (receipt_due_at,order_id);

CREATE TABLE commerce_sim_settlement (
    settlement_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '模拟结算业务 ID，用作账本永久唯一标识',
    order_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '每笔已收货订单唯一结算单',
    merchant_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '成交快照归属店铺，店主查询带此范围',
    gross_minor BIGINT NOT NULL COMMENT '权威模拟实付金额，分',
    refund_minor BIGINT NOT NULL DEFAULT 0 COMMENT '已生效退款占用金额，分',
    net_minor BIGINT NOT NULL COMMENT '担保转给店铺的净额，分；首期手续费为零',
    status VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT 'ELIGIBLE' COMMENT 'ELIGIBLE 待拨、SETTLED 已转移、CANCELLED 净额为零',
    due_at DATETIME(3) NOT NULL COMMENT '确认收货时生成的策略截止 UTC 时间，精度毫秒',
    next_attempt_at DATETIME(3) NOT NULL COMMENT '失败或售后暂停时单次延后的重试 UTC 时间，精度毫秒',
    ledger_tx_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL COMMENT '已提交的复式账本交易号；未入账或净额为零为空',
    settled_at DATETIME(3) DEFAULT NULL COMMENT '实际完成转移 UTC 时间，精度毫秒；未转移为空',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '结算单创建 UTC 时间，精度毫秒',
    PRIMARY KEY (settlement_id),
    UNIQUE KEY uk_commerce_sim_settlement_order (order_id),
    UNIQUE KEY uk_commerce_sim_settlement_ledger (ledger_tx_id),
    KEY idx_commerce_sim_settlement_shop (merchant_id,settlement_id),
    KEY idx_commerce_sim_settlement_due (status,next_attempt_at,order_id),
    CONSTRAINT chk_commerce_sim_settlement CHECK (gross_minor>0 AND refund_minor BETWEEN 0 AND gross_minor
        AND net_minor=gross_minor-refund_minor AND
        ((status='ELIGIBLE' AND net_minor>0 AND ledger_tx_id IS NULL AND settled_at IS NULL) OR
         (status='SETTLED' AND net_minor>0 AND ledger_tx_id IS NOT NULL AND settled_at IS NOT NULL) OR
         (status='CANCELLED' AND net_minor=0 AND ledger_tx_id IS NULL AND settled_at IS NULL)))
) ENGINE=InnoDB COMMENT='模拟收货后的担保结算，资金转移与状态同事务提交';
