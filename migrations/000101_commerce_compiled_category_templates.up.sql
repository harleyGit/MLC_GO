ALTER TABLE commerce_category_template
    ADD COLUMN rules JSON DEFAULT NULL COMMENT '本层字典绑定及继承策略；内联旧版本为空，attributes仍是商家使用的已编译快照',
    ADD COLUMN published_by VARCHAR(255) DEFAULT NULL COMMENT '平台发布人ID，旧版或尚未发布为空';

-- 只为已有一级行业体系下尚无模板/商品的普通末级类目提供业务起步模板。
-- V1 仍保留给历史上隐式空模板，已有 V1/V2 及模板、商品和 SKU 完全不改写。
INSERT INTO commerce_category_template(category_id,product_type,version,published,attributes,created_by,published_at,rules,published_by)
WITH RECURSIVE tree AS (
    SELECT id,depth,id root_id FROM commerce_category
    WHERE id IN ('MLC-DIGITAL','MLC-APPLIANCE','MLC-CLOTHING','MLC-BEAUTY','MLC-FOOD','MLC-HOME','MLC-BABY',
        'MLC-SPORT','MLC-AUTO','MLC-BOOK','MLC-PET','MLC-MEMBERSHIP','GIFT-0016') AND depth=1 AND status=1 AND regulated=0
    UNION ALL
    SELECT c.id,c.depth,t.root_id FROM tree t JOIN commerce_category c ON c.parent_id=t.id AND c.depth=t.depth+1
    WHERE t.depth<3 AND c.status=1 AND c.regulated=0 AND c.publish_enabled=1
), leaf AS (
    SELECT t.id,t.root_id FROM tree t
    WHERE NOT EXISTS(SELECT 1 FROM commerce_category c WHERE c.parent_id=t.id AND c.status=1)
    AND NOT EXISTS(SELECT 1 FROM commerce_category_template x WHERE x.category_id=t.id)
    AND NOT EXISTS(SELECT 1 FROM commerce_product p WHERE p.category_id=t.id)
    AND NOT EXISTS(SELECT 1 FROM commerce_product_version v WHERE v.category_id=t.id)
    ORDER BY t.id LIMIT 512
), definitions AS (
    SELECT l.id,l.root_id,s.seq,s.role,s.control,s.required,a.attribute_id,a.code,a.name,a.data_type,a.unit_dimension,a.default_unit,a.default_values,
        (SELECT JSON_ARRAYAGG(JSON_OBJECT('id',o.option_id,'label',o.label,'hex',o.hex_color))
            FROM commerce_attribute_option o WHERE o.attribute_id=a.attribute_id AND o.enabled=1) options
    FROM leaf l JOIN JSON_TABLE(CASE l.root_id
        WHEN 'MLC-DIGITAL' THEN '[[\"brand\",\"basic\",\"text\",0],[\"model\",\"basic\",\"text\",0],[\"color\",\"sale\",\"color_select\",0],[\"warranty\",\"fulfillment\",\"measurement\",0]]'
        WHEN 'MLC-APPLIANCE' THEN '[[\"brand\",\"basic\",\"text\",0],[\"rated_power\",\"basic\",\"measurement\",0],[\"color\",\"sale\",\"color_select\",0],[\"install\",\"fulfillment\",\"textarea\",0]]'
        WHEN 'MLC-CLOTHING' THEN '[[\"fabric\",\"basic\",\"select\",0],[\"color\",\"sale\",\"color_select\",0],[\"size\",\"sale\",\"multi_select\",0]]'
        WHEN 'MLC-BEAUTY' THEN '[[\"brand\",\"basic\",\"text\",0],[\"color\",\"sale\",\"color_select\",0],[\"certification\",\"compliance\",\"text\",0]]'
        WHEN 'MLC-FOOD' THEN '[[\"origin\",\"basic\",\"text\",0],[\"flavor\",\"sale\",\"multi_select\",0],[\"shelf_life\",\"fulfillment\",\"measurement\",0]]'
        WHEN 'MLC-HOME' THEN '[[\"material\",\"basic\",\"select\",0],[\"color\",\"sale\",\"color_select\",0],[\"install\",\"fulfillment\",\"textarea\",0]]'
        WHEN 'MLC-BABY' THEN '[[\"age_range\",\"basic\",\"text\",0],[\"color\",\"sale\",\"color_select\",0],[\"certification\",\"compliance\",\"text\",0]]'
        WHEN 'MLC-SPORT' THEN '[[\"brand\",\"basic\",\"text\",0],[\"color\",\"sale\",\"color_select\",0],[\"weight\",\"fulfillment\",\"measurement\",0]]'
        WHEN 'MLC-AUTO' THEN '[[\"compatibility\",\"basic\",\"text\",0],[\"package\",\"sale\",\"multi_select\",0],[\"install\",\"fulfillment\",\"textarea\",0]]'
        WHEN 'MLC-BOOK' THEN '[[\"author\",\"basic\",\"text\",0],[\"publisher\",\"basic\",\"text\",0],[\"isbn\",\"compliance\",\"text\",0],[\"binding\",\"sale\",\"multi_select\",0]]'
        WHEN 'MLC-PET' THEN '[[\"application\",\"basic\",\"text\",0],[\"package\",\"sale\",\"multi_select\",0],[\"weight\",\"fulfillment\",\"measurement\",0]]'
        WHEN 'MLC-MEMBERSHIP' THEN '[[\"benefits\",\"entitlement\",\"textarea\",1],[\"membership_level\",\"sale\",\"multi_select\",1],[\"duration\",\"sale\",\"multi_select\",1]]'
        ELSE '[[\"material\",\"basic\",\"select\",0],[\"color\",\"sale\",\"color_select\",0],[\"custom_notes\",\"customization\",\"textarea\",0]]'
      END,'$[*]' COLUMNS(seq FOR ORDINALITY,id VARCHAR(32) PATH '$[0]',role VARCHAR(16) PATH '$[1]',control VARCHAR(16) PATH '$[2]',required TINYINT PATH '$[3]')) s
    JOIN commerce_attribute a ON a.attribute_id=CONVERT(s.id USING ascii) COLLATE ascii_bin AND a.enabled=1
)
SELECT id,IF(root_id='MLC-MEMBERSHIP','MEMBERSHIP_CARD','PHYSICAL'),2,1,
    JSON_ARRAYAGG(JSON_OBJECT('attributeId',attribute_id,'code',code,'name',name,'dataType',data_type,'kind',role,
        'inputType',control,'required',JSON_EXTRACT(IF(required=1,'true','false'),'$'),'unitDimension',unit_dimension,
        'unit',default_unit,'maxValues',IF(role='sale',12,1),'maxLength',IF(control='textarea',512,64),'sortOrder',seq,
        'filterable',JSON_EXTRACT(IF(data_type='enum','true','false'),'$'),
        'hiddenInDetail',JSON_EXTRACT(IF(role='compliance','true','false'),'$'),
        'options',COALESCE(options,JSON_ARRAY()),'defaultValues',default_values)),
    'migration-000101',UTC_TIMESTAMP(3),
    JSON_OBJECT('allowCustomDimension',JSON_EXTRACT(IF(root_id='GIFT-0016','true','false'),'$'),
        'bindings',JSON_ARRAYAGG(JSON_OBJECT('optionPolicy','all','rule',JSON_OBJECT(
        'attributeId',attribute_id,'kind',role,'inputType',control,'required',JSON_EXTRACT(IF(required=1,'true','false'),'$'),
        'maxValues',IF(role='sale',12,1),'maxLength',IF(control='textarea',512,64),'sortOrder',seq,
        'filterable',JSON_EXTRACT(IF(data_type='enum','true','false'),'$'),'hiddenInDetail',JSON_EXTRACT(IF(role='compliance','true','false'),'$'))))),
    'migration-000101'
FROM definitions GROUP BY id,root_id;
