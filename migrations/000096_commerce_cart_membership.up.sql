CREATE TABLE commerce_cart_item (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '购物车有界读取顺序',
    user_id VARCHAR(255) NOT NULL COMMENT '登录买家 ID，只能操作本人购物车',
    product_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '商品业务 ID',
    sku_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '已选择 SKU 的业务 ID',
    quantity TINYINT UNSIGNED NOT NULL COMMENT '期望购买件数，1–10；不预占库存',
    PRIMARY KEY (id),
    UNIQUE KEY uk_commerce_cart_sku (user_id,product_id,sku_id),
    KEY idx_commerce_cart_user (user_id,id),
    CONSTRAINT chk_commerce_cart_qty CHECK (quantity BETWEEN 1 AND 10)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='人民币商城个人购物车，不保存成交价格或地址';

CREATE TABLE commerce_membership_plan (
    plan_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '店铺权益方案业务 ID',
    version INT UNSIGNED NOT NULL COMMENT '方案版本，从 1 单调递增且不可覆盖',
    merchant_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '权益适用的已批准店铺；不可跨店绑定',
    name VARCHAR(96) NOT NULL COMMENT '权益方案的展示名称',
    level VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '稳定会员等级，例如 standard、premium',
    duration_days SMALLINT UNSIGNED NOT NULL COMMENT '开通或续期天数，1–3660 天',
    discount_bps SMALLINT UNSIGNED NOT NULL COMMENT '适用商品实付比例，基点；9500 表示 95 折',
    discount_cap_cent BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '单笔优惠最高人民币分；0 不设额外上限',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '版本创建时间，UTC 毫秒',
    PRIMARY KEY (plan_id,version),
    KEY idx_commerce_plan_shop (merchant_id,plan_id,version),
    CONSTRAINT chk_commerce_plan_rules CHECK (version>0 AND duration_days BETWEEN 1 AND 3660 AND discount_bps BETWEEN 5000 AND 10000)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='商家版本化会员权益，旧 SKU 及订单继续使用原方案版本';

CREATE TABLE commerce_membership_order (
    order_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '已有 commerce_order 的业务 ID；同订单最多一份权益快照',
    plan_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '下单时使用的权益方案业务 ID',
    plan_version INT UNSIGNED NOT NULL COMMENT '下单时固定的权益方案版本',
    level VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '下单时会员等级；相同等级续期，不合并升级',
    duration_days SMALLINT UNSIGNED NOT NULL COMMENT '本次开通或续期的天数',
    discount_bps SMALLINT UNSIGNED NOT NULL COMMENT '固定支付比例，单位基点',
    discount_cap_cent BIGINT UNSIGNED NOT NULL COMMENT '每单最高优惠人民币分；0 不额外限制',
    PRIMARY KEY (order_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='会员卡订单权益履约快照，不保存收件地址';

CREATE TABLE commerce_membership_grant (
    order_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '已验签模拟订单 ID，同订单至多开通一次',
    user_id VARCHAR(255) NOT NULL COMMENT '领取权益的买家 ID，仅本人查询',
    merchant_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '权益适用的店铺 ID',
    level VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '独立会员等级，按同等级续期',
    valid_from DATETIME(3) NOT NULL COMMENT '权益开始时间，UTC 毫秒',
    valid_until DATETIME(3) NOT NULL COMMENT '权益到期时间，不含，UTC 毫秒',
    discount_bps SMALLINT UNSIGNED NOT NULL COMMENT '比例基点，9500 表示 95 折',
    discount_cap_cent BIGINT UNSIGNED NOT NULL COMMENT '单笔优惠上限人民币分，0 表示不限制',
    revoked TINYINT NOT NULL DEFAULT 0 COMMENT '0 可生效，1 已退款撤销',
    PRIMARY KEY (order_id),
    KEY idx_commerce_grant_user (user_id,merchant_id,revoked,valid_until),
    KEY idx_commerce_grant_level (user_id,merchant_id,level,revoked,valid_until)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='隔离 debug 模拟会员权益，绝不用于正式付款或 IAM';

ALTER TABLE commerce_order
    ADD COLUMN discount_cent BIGINT NOT NULL DEFAULT 0 COMMENT '平台店铺权益优惠金额，人民币分；旧订单保持零',
    ADD COLUMN membership_grant_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL COMMENT '折扣命中的模拟会员权益订单 ID；未使用为空',
    ADD KEY idx_commerce_order_membership_discount (membership_grant_id,status),
    DROP CHECK chk_commerce_order_amount,
    ADD CONSTRAINT chk_commerce_order_amount CHECK (unit_price_cent>0 AND discount_cent>=0 AND total_cent>0 AND total_cent=unit_price_cent*quantity-discount_cent);
