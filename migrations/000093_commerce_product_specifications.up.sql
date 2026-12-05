-- 兼容旧单买商品及订单。旧版本没有模板版本、快照类目和结构化 SKU 规格，不做全量回写。
ALTER TABLE commerce_product_version
    ADD COLUMN category_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL COMMENT '审核版本独立类目；历史空值使用商品主表类目',
    ADD COLUMN product_type VARCHAR(24) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT 'PHYSICAL' COMMENT '商品类型：PHYSICAL 实物，MEMBERSHIP_CARD 会员卡',
    ADD COLUMN template_version INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '固定类目模板版本；0 为旧协议',
    ADD COLUMN attributes_json JSON DEFAULT NULL COMMENT '商家输入的属性 ID 与原始值，不含 SKU 规格',
    ADD COLUMN attribute_display_json JSON DEFAULT NULL COMMENT '与审核版本绑定的参数名、值和单位的公开快照',
    ADD KEY idx_commerce_product_version_category (category_id,product_id);

ALTER TABLE commerce_sku
    DROP INDEX uk_commerce_sku_id,
    ADD UNIQUE INDEX uk_commerce_sku_version_id (sku_id,content_version),
    ADD COLUMN spec_pairs_json JSON DEFAULT NULL COMMENT '稳定属性与规格值 ID 对，NULL 为旧展示键值规格',
    ADD COLUMN group_price_cent BIGINT DEFAULT NULL COMMENT '拼单展示价，单位分；NULL 未配置，不能代替成交报价',
    ADD COLUMN image_url VARCHAR(1024) NOT NULL DEFAULT '' COMMENT '同商品已授权图片 URL；空时用主图',
    ADD COLUMN membership_plan_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '会员 SKU 权益方案 ID；实物为空',
    ADD COLUMN membership_plan_version INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '该 SKU 独立固定的权益版本；实物为 0';

CREATE TABLE commerce_sku_identity (
    product_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '商品业务 ID，限定规格哈希与商家编码作用域',
    spec_hash BINARY(32) NOT NULL COMMENT '规范化属性 ID 与值 ID 的 SHA-256',
    sku_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '稳定 SKU 业务 ID，同组合跨审核版本保留',
    sku_code VARCHAR(100) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '绑定库存的商家编码，已创建组合不允许更换或复用',
    PRIMARY KEY (product_id,spec_hash),
    UNIQUE KEY uk_commerce_identity_id (sku_id),
    UNIQUE KEY uk_commerce_identity_code (product_id,sku_code)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='结构化 SKU 的稳定身份墓碑，停售也保留，防止重用订单及库存编码';
