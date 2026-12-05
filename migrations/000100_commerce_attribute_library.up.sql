CREATE TABLE commerce_attribute_group (
    group_code VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '平台稳定分组编码，不决定该属性在模板里的角色',
    name VARCHAR(64) NOT NULL COMMENT '运维展示名称',
    sort_order SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '分组排序，越小越靠前',
    PRIMARY KEY (group_code)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='公共商品属性分组';

CREATE TABLE commerce_attribute (
    attribute_id VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '稳定属性ID，历史属性沿用原模板ID，新项由服务端分配',
    code VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '全局唯一业务编码，创建后保留且不得复用',
    name VARCHAR(32) NOT NULL COMMENT '运维与模板候选名称，已发布模板保留原名称',
    group_code VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '所属公共属性分组',
    data_type VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'string/integer/decimal/boolean/enum/date/measurement/reference/media/object',
    unit_dimension VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '量纲；非计量类型为空',
    default_unit VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '计量默认单位；其他类型为空',
    description VARCHAR(512) NOT NULL DEFAULT '' COMMENT '平台属性说明，纯文本，可空字符串',
    default_values JSON NOT NULL COMMENT '供新模板编辑的可修改默认值；数组最长20',
    enabled TINYINT NOT NULL DEFAULT 1 COMMENT '1启用，0软删除；不修改已发布模板',
    version INT UNSIGNED NOT NULL DEFAULT 1 COMMENT '并发版本；属性及标准值同事务递增',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '最近修改时间，UTC毫秒',
    PRIMARY KEY (attribute_id),
    UNIQUE KEY uk_commerce_attribute_code (code),
    KEY idx_commerce_attribute_enabled (enabled,code),
    KEY idx_commerce_attribute_name (name,code),
    CONSTRAINT fk_commerce_attribute_group FOREIGN KEY (group_code) REFERENCES commerce_attribute_group(group_code),
    CONSTRAINT chk_commerce_attribute_type CHECK (data_type IN ('string','integer','decimal','boolean','enum','date','measurement','reference','media','object')),
    CONSTRAINT chk_commerce_attribute_state CHECK (enabled IN (0,1) AND version>0 AND JSON_TYPE(default_values)='ARRAY' AND JSON_LENGTH(default_values)<=20)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='公共属性定义；类目角色、必填等留在类目模板';

CREATE TABLE commerce_attribute_option (
    attribute_id VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '公共属性ID，限定标准值作用域',
    option_id VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '属性下稳定选项ID；与属性ID组合标识唯一标准值',
    label VARCHAR(64) NOT NULL COMMENT '标准选项展示文案，修改不改变SKU哈希',
    hex_color CHAR(7) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '可选的#RRGGBB色号；空为无色块',
    enabled TINYINT NOT NULL DEFAULT 1 COMMENT '1可用于新模板编译，0停用并保留标识',
    sort_order SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '同属性内的显示顺序，取完整请求数组的下标',
    PRIMARY KEY (attribute_id,option_id),
    KEY idx_commerce_option_order (attribute_id,sort_order,option_id),
    CONSTRAINT fk_commerce_option_attribute FOREIGN KEY (attribute_id) REFERENCES commerce_attribute(attribute_id),
    CONSTRAINT chk_commerce_option_status CHECK (enabled IN (0,1))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='平台标准属性值；不接受商家自定义值';

INSERT INTO commerce_attribute_group(group_code,name,sort_order) VALUES
    ('general','通用信息',10),('appearance','外观与材质',20),('specification','规格与计量',30),
    ('fulfillment','履约与保养',40),('compliance','合规与资质',50),('entitlement','会员与权益',60),('customization','定制信息',70);

-- 原模板已引用的属性/值 ID 保持不变；其它种子是公开的业务字典，不是商品或测试订单。
SET @hg_commerce_attribute_seed = '[
 ["brand","品牌","general","string","","",[],[]],["model","型号","general","string","","",[],[]],
 ["os","操作系统","general","enum","","",["android"],[["android","Android"],["ios","iOS"],["other","其他"]]],
 ["screen_size","屏幕尺寸","specification","measurement","length","inch",[],[]],
 ["battery_capacity","电池容量","specification","measurement","electric_charge","mAh",[],[]],
 ["color","颜色","appearance","enum","","",["black"],[["black","黑色","#222222"],["white","白色","#FFFFFF"],["blue","蓝色","#438BFA"],["navy","藏青","#142A53"],["red","红色","#D83D42"],["green","绿色","#308454"]]],
 ["ram","运行内存","specification","enum","","",["8gb"],[["4gb","4GB"],["6gb","6GB"],["8gb","8GB"],["12gb","12GB"],["16gb","16GB"],["32gb","32GB"],["64gb","64GB"]]],
 ["capacity","存储容量","specification","enum","","",["256gb"],[["64gb","64GB"],["128gb","128GB"],["256gb","256GB"],["512gb","512GB"],["1tb","1TB"],["2tb","2TB"]]],
 ["network","网络制式","specification","enum","","",[],[["4g","4G"],["5g","5G"]]],
 ["network_band","5G 频段","specification","string","","",[],[]],
 ["fabric","面料","appearance","enum","","",["cotton"],[["cotton","纯棉"],["blend","混纺"],["synthetic","化纤"]]],
 ["size","尺码","specification","enum","","",["m"],[["xs","XS"],["s","S"],["m","M"],["l","L"],["xl","XL"],["xxl","XXL"]]],
 ["shoe_size","鞋码","specification","enum","","",[],[["35","35"],["36","36"],["37","37"],["38","38"],["39","39"],["40","40"],["41","41"],["42","42"],["43","43"],["44","44"]]],
 ["material","材质","appearance","enum","","",[],[["wood","木材"],["metal","金属"],["glass","玻璃"],["plastic","塑料"],["cotton","棉"]]],
 ["author","作者","general","string","","",[],[]],["publisher","出版社","general","string","","",[],[]],
 ["isbn","ISBN","compliance","string","","",[],[]],
 ["binding","装帧","appearance","enum","","",["paperback"],[["paperback","平装"],["hardback","精装"]]],
 ["origin","产地","general","string","","",[],[]],
 ["shelf_life","保质期","fulfillment","measurement","duration","day",[],[]],
 ["flavor","口味","appearance","enum","","",["original"],[["original","原味"],["sweet","甜味"],["spicy","辣味"]]],
 ["package","包装","specification","enum","","",["single"],[["single","单件装"],["double","两件装"],["triple","三件装"],["five","五件装"],["ten","十件装"]]],
 ["net_content","净含量","specification","measurement","mass","g",[],[]],
 ["weight","重量","fulfillment","measurement","mass","kg",[],[]],
 ["rated_power","额定功率","specification","measurement","power","W",[],[]],
 ["volume","容量","specification","measurement","volume","mL",[],[]],
 ["install","安装说明","fulfillment","string","","",[],[]],
 ["warranty","保修期限","fulfillment","measurement","duration","day",[],[]],
 ["certification","资质备案编号","compliance","string","","",[],[]],
 ["age_range","适用年龄","general","string","","",[],[]],["application","适用范围","general","string","","",[],[]],
 ["compatibility","适配型号","general","string","","",[],[]],
 ["benefits","权益说明","entitlement","string","","",[],[]],
 ["membership_level","会员等级","entitlement","enum","","",["standard"],[["standard","普通会员"],["premium","高级会员"]]],
 ["duration","有效期","entitlement","enum","","",["d30"],[["d7","7 天"],["d30","30 天"],["d90","90 天"],["d180","180 天"],["d365","365 天"]]],
 ["custom_notes","定制说明","customization","string","","",[],[]],
 ["guide_image","参考图片","customization","media","","",[],[]],
 ["supported","是否支持","general","boolean","","",[],[]],
 ["release_date","发行日期","general","date","","",[],[]],
 ["quantity","数量","specification","integer","","",[],[]]
]';
INSERT INTO commerce_attribute(attribute_id,code,name,group_code,data_type,unit_dimension,default_unit,default_values)
SELECT s.id,s.id,s.name,s.group_code,s.data_type,s.dimension,s.unit,s.defaults
FROM JSON_TABLE(@hg_commerce_attribute_seed,'$[*]' COLUMNS(
    id VARCHAR(32) PATH '$[0]',name VARCHAR(32) PATH '$[1]',group_code VARCHAR(32) PATH '$[2]',
    data_type VARCHAR(16) PATH '$[3]',dimension VARCHAR(16) PATH '$[4]',unit VARCHAR(16) PATH '$[5]',defaults JSON PATH '$[6]')) s;
INSERT INTO commerce_attribute_option(attribute_id,option_id,label,hex_color,sort_order)
SELECT s.id,s.option_id,s.label,COALESCE(s.hex_color,''),s.position-1
FROM JSON_TABLE(@hg_commerce_attribute_seed,'$[*]' COLUMNS(id VARCHAR(32) PATH '$[0]',
    NESTED PATH '$[7][*]' COLUMNS(position FOR ORDINALITY,option_id VARCHAR(32) PATH '$[0]',label VARCHAR(64) PATH '$[1]',hex_color VARCHAR(7) PATH '$[2]'))) s
WHERE s.option_id IS NOT NULL;
SET @hg_commerce_attribute_seed = NULL;

START TRANSACTION;
INSERT INTO iam_permissions(permission_code,description) VALUES
    ('mall:attribute:read','读取平台公共商品属性及标准值'),
    ('mall:attribute:create','创建公共商品属性及其标准值'),
    ('mall:attribute:update','编辑或停用公共商品属性及其标准值');
INSERT INTO iam_role_permissions(role_id,permission_id)
SELECT r.id,p.id FROM iam_roles r JOIN iam_permissions p
    ON p.permission_code IN ('mall:attribute:read','mall:attribute:create','mall:attribute:update')
WHERE r.role_code='super_admin' AND r.status=1;
UPDATE iam_policy_revision SET revision=revision+1 WHERE id=1;
COMMIT;
