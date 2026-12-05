-- 旧商品不做全量回写；首次运营变更或重新审核前保留原查询回退。
CREATE TABLE commerce_product_projection (
    product_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'SPU 商品 ID，公开列表以唯一键关联',
    content_version BIGINT UNSIGNED NOT NULL COMMENT '来源已批准内容版本，必须匹配主表发布指针',
    source_version BIGINT UNSIGNED NOT NULL COMMENT '来源商品写版本，防止旧投影覆盖新事实',
    min_price_cent BIGINT NOT NULL COMMENT '启用 SKU 最低单买价，人民币分；全停用为 0',
    max_price_cent BIGINT NOT NULL COMMENT '启用 SKU 最高单买价，人民币分；全停用为 0',
    min_group_price_cent BIGINT DEFAULT NULL COMMENT '启用 SKU 最低拼单展示价，人民币分；NULL 表示未设置',
    sku_count SMALLINT UNSIGNED NOT NULL COMMENT '已审核 SKU 数，包含已停用款；最多 500',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '读模型更新时间，UTC 毫秒',
    PRIMARY KEY (product_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='公开目录价格摘要；实时库存由规格接口独立查询';
ALTER TABLE commerce_product ADD KEY idx_commerce_product_sale_id(sale_status,id);
