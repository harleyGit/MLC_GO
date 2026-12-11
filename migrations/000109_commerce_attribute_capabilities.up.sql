ALTER TABLE commerce_attribute
    ADD COLUMN sku_capable TINYINT DEFAULT NULL COMMENT '是否允许销售规格；NULL兼容旧属性，枚举和标准引用默认允许',
    ADD COLUMN filter_capable TINYINT DEFAULT NULL COMMENT '是否允许公开搜索筛选；NULL兼容旧属性，商品图片默认不允许',
    ADD CONSTRAINT chk_commerce_attribute_capabilities CHECK (sku_capable IN (0,1) AND filter_capable IN (0,1));

CREATE TABLE commerce_template_attribute_usage (
    category_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '直接绑定属性的类目ID；继承由来源类目代表',
    product_type VARCHAR(24) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '商品类型：PHYSICAL实物或MEMBERSHIP_CARD会员卡',
    published TINYINT NOT NULL COMMENT '0为最新待发布草稿，1为当前已发布模板；历史版本不进入本表',
    attribute_id VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '公共属性库的稳定ID',
    is_sale TINYINT NOT NULL COMMENT '1表示该引用用于销售规格，0表示非销售属性',
    PRIMARY KEY (category_id,product_type,published,attribute_id),
    KEY idx_commerce_template_usage_attribute (attribute_id,category_id,is_sale),
    KEY idx_commerce_template_usage_sale (attribute_id,is_sale),
    CONSTRAINT fk_commerce_template_usage_category FOREIGN KEY (category_id) REFERENCES commerce_category(id) ON UPDATE CASCADE ON DELETE CASCADE,
    CONSTRAINT fk_commerce_template_usage_attribute FOREIGN KEY (attribute_id) REFERENCES commerce_attribute(attribute_id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='公共属性的当前直接模板引用，用于有界运维查询和能力变更校验';

-- 各类目和类型各读取至多一个最新编辑版本、一个当前发布版本，不触及商品或历史快照。
INSERT INTO commerce_template_attribute_usage(category_id,product_type,published,attribute_id,is_sale)
WITH product_types AS (SELECT 'PHYSICAL' AS product_type UNION ALL SELECT 'MEMBERSHIP_CARD')
SELECT c.id,pt.product_type,t.published,a.attribute_id,src.kind='sale'
FROM commerce_category c CROSS JOIN product_types pt
JOIN LATERAL (
    (SELECT t1.published,t1.attributes,t1.rules FROM commerce_category_template t1
     WHERE t1.category_id=c.id AND t1.product_type=pt.product_type AND t1.effective_hash IS NULL
     ORDER BY t1.version DESC LIMIT 1)
    UNION ALL
    (SELECT t2.published,t2.attributes,t2.rules FROM commerce_category_template t2
     WHERE t2.category_id=c.id AND t2.product_type=pt.product_type AND t2.effective_hash IS NULL AND t2.published=1
     ORDER BY t2.version DESC LIMIT 1)
) t ON TRUE
JOIN JSON_TABLE(t.attributes, '$[*]' COLUMNS(attribute_id VARCHAR(32) PATH '$.attributeId',kind VARCHAR(16) PATH '$.kind')) src
JOIN commerce_attribute a ON a.attribute_id=CONVERT(src.attribute_id USING ascii) COLLATE ascii_bin
WHERE c.status=1 AND (t.rules IS NULL OR JSON_CONTAINS(JSON_EXTRACT(t.rules,'$.bindings[*].rule.attributeId'), JSON_QUOTE(src.attribute_id)))
GROUP BY c.id,pt.product_type,t.published,a.attribute_id,src.kind;
