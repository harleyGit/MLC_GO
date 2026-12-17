-- 保留商品版本 JSON、旧规格哈希、SKU、订单和库存；回退应用后才可移除新索引和表。
ALTER TABLE commerce_sku_identity
    DROP INDEX uk_commerce_identity_spec_values,
    DROP COLUMN spec_value_hash;
DROP TABLE commerce_sku_spec;
DROP TABLE commerce_product_spec_value;
