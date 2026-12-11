DROP TABLE commerce_template_attribute_usage;
ALTER TABLE commerce_attribute
    DROP CHECK chk_commerce_attribute_capabilities,
    DROP COLUMN sku_capable,
    DROP COLUMN filter_capable;
