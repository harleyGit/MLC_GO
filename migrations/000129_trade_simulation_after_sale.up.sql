ALTER TABLE commerce_sim_order
    ADD COLUMN refunded_quantity TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '当前订单累计已回补库存件数；原成交件数保留，退款成功后才增加',
    ADD COLUMN refunded_minor BIGINT NOT NULL DEFAULT 0 COMMENT '累计已成功原路退入模拟卡账户的人民币分',
    ADD COLUMN after_sale_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '当前或最近一张售后单，空表示无售后',
    ADD COLUMN after_sale_status VARCHAR(24) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '当前或最近售后状态；空表示无售后',
    ADD CONSTRAINT chk_commerce_sim_refunded CHECK (refunded_quantity<=10 AND refunded_minor>=0);

CREATE TABLE commerce_sim_after_sale (
    after_sale_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '售后业务 ID，一次最多一张有效工单',
    order_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '与支付、履约和结算共享订单行仲裁',
    buyer_id VARBINARY(255) NOT NULL COMMENT '已从订单核验的买家用户 ID，按字节精确限制详情',
    merchant_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '成交店铺身份，查询与审核必须绑定此范围',
    quantity TINYINT UNSIGNED NOT NULL COMMENT '申请退款且确认可回补的单 SKU 件数，范围 1–10',
    amount_minor BIGINT NOT NULL COMMENT '由成交单价和件数核算的模拟人民币分，不使用客户端金额',
    reason VARCHAR(240) NOT NULL COMMENT '申请理由，纯文本、不进入通知正文或日志',
    requires_return BOOLEAN NOT NULL COMMENT '已可信揽收时须输入验收工单编号后才能退款',
    status VARCHAR(24) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'REQUESTED、WAIT_RETURN、REFUND_PENDING、REFUNDED、REJECTED 或 MANUAL_REVIEW',
    version BIGINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '售后版本，店主命令仅可操作当前版本',
    proof_ref VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '店主已核验退货的内部工单编号，未收回为空',
    review_note VARCHAR(240) NOT NULL DEFAULT '' COMMENT '店主拒绝理由，纯文本；无则为空',
    exception_code VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT 'SETTLEMENT_FUNDED 或 ESCROW_MISMATCH 等必须人工复核的原因',
    next_attempt_at DATETIME(3) DEFAULT NULL COMMENT '待退款重试的 UTC 时间，毫秒精度，其他状态为空',
    refund_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL COMMENT '成功退款关联统一 refund_order，未入账为空',
    ledger_tx_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL COMMENT '成功复式退款交易 ID，未入账为空',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '申请 UTC 时间，毫秒精度',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '最新处理 UTC 时间，毫秒精度',
    PRIMARY KEY (after_sale_id),
    UNIQUE KEY uk_commerce_sim_after_sale_refund (refund_id),
    UNIQUE KEY uk_commerce_sim_after_sale_ledger (ledger_tx_id),
    KEY idx_commerce_sim_after_sale_shop (merchant_id,after_sale_id),
    KEY idx_commerce_sim_after_sale_order (order_id,after_sale_id),
    KEY idx_commerce_sim_after_sale_due (status,next_attempt_at,after_sale_id),
    CONSTRAINT chk_commerce_sim_after_sale CHECK (quantity BETWEEN 1 AND 10 AND amount_minor>0 AND version>0
        AND ((status='REFUNDED' AND refund_id IS NOT NULL AND ledger_tx_id IS NOT NULL)
             OR (status IN ('REQUESTED','WAIT_RETURN','REFUND_PENDING','REJECTED','MANUAL_REVIEW') AND refund_id IS NULL AND ledger_tx_id IS NULL))
        AND ((status='REFUND_PENDING' AND next_attempt_at IS NOT NULL) OR (status<>'REFUND_PENDING' AND next_attempt_at IS NULL)))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='模拟售后单，审核、退货验收与退款入账状态可追踪';
