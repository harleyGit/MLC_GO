-- 只扩展结构；历史 SKU 从固定商品版本分批补齐，原表的 SKU、订单、价格和库存不回写。
CREATE TABLE commerce_product_spec_value (
    spu_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '商品业务 ID，对应 commerce_product_version.product_id',
    content_version BIGINT UNSIGNED NOT NULL COMMENT '商品内容版本；规格名称、归类及图片随本版本审核，销售状态随关联 SKU',
    attribute_id VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '冻结的模板属性 ID，或者本商品的专属维度 ID',
    spec_value_id BINARY(32) NOT NULL COMMENT '服务端生成的稳定规格实例 ID，同商品同值跨版本保留；API 表示为小写十六进制',
    input_value VARCHAR(72) COLLATE utf8mb4_bin NOT NULL COMMENT '兼容草稿协议的原始选值；计量值保留该版本的数值和单位写法',
    standard_option_id VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL COMMENT '冻结模板中归类用的标准选项 ID，NULL 表示不参与标准选项归类',
    value_source VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'standard 平台标准，custom 商家自定义或展示别名，typed 类型化计量值',
    display_label VARCHAR(128) NOT NULL COMMENT '本版本的规格显示名，不参与 SKU 身份',
    normalized_label VARCHAR(128) COLLATE utf8mb4_bin NOT NULL COMMENT '按 Go 字符小写规则规范化的显示名称，用于区分和核对规格',
    value_json JSON DEFAULT NULL COMMENT '类型化值的量纲及基础单位精确值；其它来源为 NULL',
    image_asset_id BIGINT UNSIGNED DEFAULT NULL COMMENT '同商品 commerce_media.id；无规格图或历史素材已移除时为 NULL',
    sort_order SMALLINT UNSIGNED NOT NULL COMMENT '本版本同维度值的展示顺序，从 1 开始',
    created_at DATETIME(3) NOT NULL COMMENT '所属商品内容版本创建时间，UTC 毫秒；每个内容版本冻结保存',
    PRIMARY KEY (spu_id,content_version,attribute_id,spec_value_id),
    CONSTRAINT fk_commerce_spec_value_version FOREIGN KEY (spu_id,content_version)
        REFERENCES commerce_product_version(product_id,content_version) ON DELETE CASCADE,
    CONSTRAINT chk_commerce_spec_value_source CHECK (value_source IN ('standard','custom','typed'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='商品规格值实例快照，按商品内容版本隔离审核中的名称、归类及图片';

CREATE TABLE commerce_sku_spec (
    sku_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '已成交或可销售的稳定 SKU ID',
    content_version BIGINT UNSIGNED NOT NULL COMMENT 'SKU 所属商品内容版本，同一 SKU 在不同版本各自保存关联',
    spu_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '所属商品业务 ID，限定可关联规格值的范围',
    attribute_id VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '销售规格维度，每款同维度仅允许一个值',
    spec_value_id BINARY(32) NOT NULL COMMENT '当前维度选择的商品规格实例 ID，独立于标准归类',
    sort_order TINYINT UNSIGNED NOT NULL COMMENT '此维度在已保存组合中的顺序，从 1 开始',
    PRIMARY KEY (sku_id,content_version,attribute_id),
    KEY idx_commerce_sku_spec_value (spu_id,content_version,attribute_id,spec_value_id),
    CONSTRAINT fk_commerce_sku_spec_sku FOREIGN KEY (sku_id,content_version)
        REFERENCES commerce_sku(sku_id,content_version) ON DELETE CASCADE,
    CONSTRAINT fk_commerce_sku_spec_value FOREIGN KEY (spu_id,content_version,attribute_id,spec_value_id)
        REFERENCES commerce_product_spec_value(spu_id,content_version,attribute_id,spec_value_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='SKU 及内容版本到商品规格值实例的逐维关联';

-- 保留旧哈希用于滚动部署和历史定位。只增加列及索引，不更新历史 SKU 身份。
ALTER TABLE commerce_sku_identity
    ADD COLUMN spec_value_hash BINARY(32) DEFAULT NULL COMMENT '按属性和商品规格实例 ID 排序后计算的 SKU 匹配键哈希；NULL 为待回填',
    ALGORITHM=INSTANT;
ALTER TABLE commerce_sku_identity
    ADD UNIQUE KEY uk_commerce_identity_spec_values (product_id,spec_value_hash),
    ALGORITHM=INPLACE, LOCK=NONE;
