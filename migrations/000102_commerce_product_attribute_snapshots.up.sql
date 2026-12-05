-- 仅追加版本化快照，不补写历史商品，不改变价格、库存、SKU 哈希或订单。
ALTER TABLE commerce_product_version
    ADD COLUMN custom_specs_json JSON DEFAULT NULL COMMENT '本SPU内容版本的私有规格定义及别名；历史未配置为空',
    ADD COLUMN attribute_filter_pairs_json JSON DEFAULT NULL COMMENT '当前审核版本可公开筛选的非销售枚举键值对；历史没有投影时为空';
ALTER TABLE commerce_sku
    ADD COLUMN filter_pairs_json JSON DEFAULT NULL COMMENT '含标准别名的同SKU检索快照；没有别名时沿用原规格键值对';
