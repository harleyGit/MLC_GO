-- 审核版本可共享 SKU ID。若已产生共享 ID，恢复原唯一键会拒绝而非破坏待审/已审记录。
ALTER TABLE commerce_sku
    ADD UNIQUE INDEX uk_commerce_sku_id (sku_id),
    DROP INDEX uk_commerce_sku_version_id,
    DROP COLUMN spec_pairs_json,
    DROP COLUMN group_price_cent,
    DROP COLUMN image_url,
    DROP COLUMN membership_plan_id,
    DROP COLUMN membership_plan_version;
ALTER TABLE commerce_product_version
    DROP INDEX idx_commerce_product_version_category,
    DROP COLUMN category_id,
    DROP COLUMN product_type,
    DROP COLUMN template_version,
    DROP COLUMN attributes_json,
    DROP COLUMN attribute_display_json;
DROP TABLE commerce_sku_identity;
