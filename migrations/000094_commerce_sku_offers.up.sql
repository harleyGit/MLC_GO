CREATE TABLE commerce_sku_offer (
    product_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '所属商品业务 ID，限定库存编码作用域',
    sku_code VARCHAR(100) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '跨版本不可重用的库存编码',
    price_cent BIGINT NOT NULL COMMENT '当前单买价，人民币分',
    group_price_cent BIGINT DEFAULT NULL COMMENT '当前拼单展示价，人民币分；NULL 为未开通拼单价',
    disabled TINYINT NOT NULL DEFAULT 0 COMMENT '0 可展示，1 已停用；历史订单仍可履约',
    version BIGINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '价格或停用状态乐观锁版本',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '运营价变更时间，UTC 毫秒',
    PRIMARY KEY (product_id,sku_code),
    CONSTRAINT chk_commerce_offer_amount CHECK (price_cent BETWEEN 1 AND 1000000000 AND (group_price_cent IS NULL OR group_price_cent BETWEEN 1 AND price_cent)),
    CONSTRAINT chk_commerce_offer_status CHECK (disabled IN (0,1) AND version>0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='审核快照之外的 SKU 即时价格和停用状态，交易重新读取权威价格';
