-- 加法迁移：已有订单仍为原 debug 模式；不启动渠道，也不写钱包。
ALTER TABLE commerce_order
    ADD COLUMN checkout_mode TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '交易通道：0旧隔离交易，1正式结算',
    MODIFY COLUMN status TINYINT NOT NULL DEFAULT 1 COMMENT '1待付、2已付可履约、3已发货、4完成、5关闭、6已退款、7已付待成团、8退款中',
    MODIFY COLUMN discount_cent BIGINT NOT NULL DEFAULT 0 COMMENT '总优惠金额，人民币分；正式结算包含已扣 M 币抵扣',
    ADD KEY idx_commerce_mode_expiry (checkout_mode,status,expire_at,id),
    DROP CHECK chk_commerce_order_status,
    ADD CONSTRAINT chk_commerce_order_status CHECK ((checkout_mode=0 AND status BETWEEN 1 AND 6) OR (checkout_mode=1 AND status BETWEEN 1 AND 8));

ALTER TABLE commerce_inventory_reservation
    MODIFY COLUMN status TINYINT NOT NULL DEFAULT 1 COMMENT '1预占、2未成交释放、3成交转已售、4正式退款退回库存',
    DROP CHECK chk_commerce_reservation_status,
    ADD CONSTRAINT chk_commerce_reservation_status CHECK (status IN (1,2,3,4));

CREATE TABLE commerce_group (
    group_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '正式拼单业务 ID',
    product_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '拼单商品业务 ID',
    sku_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '同团稳定 SKU ID，不允许混拼',
    unit_cent BIGINT NOT NULL COMMENT '开团固定拼单价，人民币分',
    target_members TINYINT UNSIGNED NOT NULL COMMENT '成团所需独立买家数量，2–10人',
    held_members TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '已占名额数，包括已收款和待付款',
    paid_members TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '渠道已确认的付款人数',
    status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '1招募，2成团，3过期失败',
    expire_at DATETIME(3) NOT NULL COMMENT '成团截止时间，UTC毫秒',
    PRIMARY KEY (group_id),
    KEY idx_commerce_group_sku (product_id,sku_id,status,expire_at,group_id),
    CONSTRAINT chk_commerce_group_counts CHECK (target_members BETWEEN 2 AND 10 AND paid_members<=held_members AND held_members<=target_members),
    CONSTRAINT chk_commerce_group_state CHECK (status IN (1,2,3) AND unit_cent>0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='正式拼单成交状态；所有名额变动锁定同一团';

CREATE TABLE commerce_checkout (
    order_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '正式 commerce_order 与统一交易订单标识',
    user_id VARCHAR(255) NOT NULL COMMENT '本人买家标识，同一买家每团最多参加一次',
    payment_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '绑定一张正式 CNY 支付尝试，不切换渠道重复付款',
    group_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL COMMENT '拼单业务 ID，单买为空',
    coin_count BIGINT UNSIGNED NOT NULL COMMENT '下单实际抵扣的整枚 M 币数，零为不抵扣',
    coin_discount_cent BIGINT NOT NULL COMMENT '订单固定抵扣现金金额，人民币分，零为未用 M 币',
    coin_debit_id BIGINT UNSIGNED DEFAULT NULL COMMENT '原钱包扣减流水 ID；未扣币为空',
    started TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '是否已请求外部渠道发起支付，1表示必须对账后才能关闭',
    close_requested TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '买家取消或过期，停止新的支付发起，等待渠道查证',
    refund_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL COMMENT '原路全额现金退款单业务 ID；无退款为空',
    refund_reference VARCHAR(128) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL COMMENT '渠道已验证的外部退款流水号',
    next_check_at DATETIME(3) DEFAULT NULL COMMENT '下一次关闭或退款对账时间，UTC毫秒；终态为空',
    PRIMARY KEY (order_id),
    UNIQUE KEY uk_commerce_checkout_payment (payment_id),
    UNIQUE KEY uk_commerce_group_user (group_id,user_id),
    KEY idx_commerce_checkout_due (next_check_at,order_id),
    KEY idx_commerce_checkout_user_pending (user_id,next_check_at),
    CONSTRAINT chk_commerce_checkout_coin CHECK ((coin_count=0 AND coin_discount_cent=0 AND coin_debit_id IS NULL) OR (coin_count BETWEEN 1 AND 100000 AND coin_discount_cent>0 AND coin_debit_id IS NOT NULL)),
    CONSTRAINT chk_commerce_checkout_flags CHECK (started IN (0,1) AND close_requested IN (0,1))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='正式收款、M 币抵扣和待补偿订单映射；复用统一支付及退款流水';
