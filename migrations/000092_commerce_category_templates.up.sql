CREATE TABLE commerce_category_template (
    category_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'commerce_category 类目业务 ID，仅启用普通叶子类目可发布模板',
    product_type VARCHAR(24) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '商品类型：PHYSICAL 实物，MEMBERSHIP_CARD 会员卡',
    version INT UNSIGNED NOT NULL COMMENT '类目和商品类型下单调递增的模板版本，从 1 起',
    published TINYINT NOT NULL DEFAULT 0 COMMENT '0 待发布，1 已发布；内容快照创建后不可覆盖',
    attributes JSON NOT NULL COMMENT '有序属性定义及校验规则数组，固定模板版本的权威快照',
    created_by VARCHAR(255) NOT NULL COMMENT '平台审核员用户 ID；初始化为 migration-000092',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '创建时间，UTC 毫秒',
    published_at DATETIME(3) DEFAULT NULL COMMENT '发布时间，UTC 毫秒；待发布为空',
    PRIMARY KEY (category_id,product_type,version),
    KEY idx_commerce_template_published (category_id,product_type,published,version),
    CONSTRAINT fk_commerce_template_category FOREIGN KEY (category_id) REFERENCES commerce_category(id) ON UPDATE CASCADE,
    CONSTRAINT chk_commerce_template_state CHECK (version>0 AND published IN (0,1)),
    CONSTRAINT chk_commerce_template_type CHECK (product_type IN ('PHYSICAL','MEMBERSHIP_CARD'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='商品类目模板历史：已发布版本允许历史草稿继续引用';

-- 保留原类目及商品关系。新类目使用独立、稳定的业务 ID，不按名称改写运营已有数据。
INSERT INTO commerce_category(id,parent_id,depth,name) VALUES
    ('MLC-DIGITAL',NULL,1,'数码影音'),
    ('MLC-APPLIANCE',NULL,1,'家用电器'),
    ('MLC-BOOK',NULL,1,'图书文具'),
    ('MLC-CLOTHING',NULL,1,'服饰鞋包'),
    ('MLC-BEAUTY',NULL,1,'美妆个护'),
    ('MLC-FOOD',NULL,1,'食品生鲜'),
    ('MLC-HOME',NULL,1,'家居日用'),
    ('MLC-SPORT',NULL,1,'运动户外'),
    ('MLC-BABY',NULL,1,'母婴玩具'),
    ('MLC-AUTO',NULL,1,'汽车用品'),
    ('MLC-PET',NULL,1,'宠物用品'),
    ('MLC-MEMBERSHIP',NULL,1,'会员权益')
ON DUPLICATE KEY UPDATE id=commerce_category.id;

INSERT INTO commerce_category(id,parent_id,depth,name) VALUES
    ('MLC-MOBILE','MLC-DIGITAL',2,'手机通讯'),
    ('MLC-KITCHEN','MLC-APPLIANCE',2,'厨房电器'),
    ('MLC-BOOKS','MLC-BOOK',2,'图书'),
    ('MLC-MEN','MLC-CLOTHING',2,'男装'),
    ('MLC-SKINCARE','MLC-BEAUTY',2,'护肤'),
    ('MLC-SNACK','MLC-FOOD',2,'休闲零食'),
    ('MLC-STORAGE','MLC-HOME',2,'居家收纳'),
    ('MLC-FITNESS','MLC-SPORT',2,'健身器材'),
    ('MLC-TOYS','MLC-BABY',2,'儿童玩具'),
    ('MLC-CAR-CARE','MLC-AUTO',2,'汽车养护'),
    ('MLC-PET-SUPPLIES','MLC-PET',2,'宠物用具'),
    ('MLC-SHOP-MEMBER','MLC-MEMBERSHIP',2,'店铺会员')
ON DUPLICATE KEY UPDATE id=commerce_category.id;

INSERT INTO commerce_category(id,parent_id,depth,name) VALUES
    ('MLC-SMARTPHONE','MLC-MOBILE',3,'智能手机'),
    ('MLC-T-SHIRT','MLC-MEN',3,'T 恤'),
    ('MLC-MEMBER-CARD','MLC-SHOP-MEMBER',3,'店铺会员卡')
ON DUPLICATE KEY UPDATE id=commerce_category.id;

INSERT INTO commerce_category_template(category_id,product_type,version,published,attributes,created_by,published_at) VALUES
    ('MLC-SMARTPHONE','PHYSICAL',1,1,'[
      {"attributeId":"brand","name":"品牌","kind":"basic","inputType":"text","required":true,"filterable":true,"maxLength":64,"defaultValues":["自有品牌"]},
      {"attributeId":"model","name":"型号","kind":"basic","inputType":"text","required":true,"maxLength":64,"defaultValues":["标准版"]},
      {"attributeId":"os","name":"操作系统","kind":"basic","inputType":"select","required":true,"options":[{"id":"android","label":"Android"},{"id":"ios","label":"iOS"},{"id":"other","label":"其他"}],"defaultValues":["android"]},
      {"attributeId":"screen_size","name":"屏幕尺寸","kind":"basic","inputType":"number","unit":"英寸","min":1,"max":20},
      {"attributeId":"color","name":"颜色","kind":"sale","inputType":"color_select","required":true,"filterable":true,"allowCustom":true,"maxValues":12,"options":[{"id":"black","label":"黑色"},{"id":"white","label":"白色"},{"id":"blue","label":"蓝色"}],"defaultValues":["black","white"]},
      {"attributeId":"ram","name":"运行内存","kind":"sale","inputType":"multi_select","maxValues":6,"options":[{"id":"8gb","label":"8GB"},{"id":"12gb","label":"12GB"},{"id":"16gb","label":"16GB"}],"defaultValues":["8gb"]},
      {"attributeId":"capacity","name":"存储容量","kind":"sale","inputType":"multi_select","required":true,"filterable":true,"maxValues":8,"options":[{"id":"128gb","label":"128GB"},{"id":"256gb","label":"256GB"},{"id":"512gb","label":"512GB"}],"defaultValues":["128gb","256gb"]}
    ]','migration-000092',UTC_TIMESTAMP(3)),
    ('MLC-T-SHIRT','PHYSICAL',1,1,'[
      {"attributeId":"brand","name":"品牌","kind":"basic","inputType":"text","maxLength":64},
      {"attributeId":"fabric","name":"面料","kind":"basic","inputType":"select","required":true,"options":[{"id":"cotton","label":"纯棉"},{"id":"blend","label":"混纺"},{"id":"synthetic","label":"化纤"}],"defaultValues":["cotton"]},
      {"attributeId":"color","name":"颜色","kind":"sale","inputType":"color_select","required":true,"allowCustom":true,"maxValues":12,"options":[{"id":"black","label":"黑色"},{"id":"white","label":"白色"},{"id":"navy","label":"藏青"}],"defaultValues":["black","white"]},
      {"attributeId":"size","name":"尺码","kind":"sale","inputType":"multi_select","required":true,"maxValues":8,"options":[{"id":"s","label":"S"},{"id":"m","label":"M"},{"id":"l","label":"L"},{"id":"xl","label":"XL"}],"defaultValues":["m","l"]}
    ]','migration-000092',UTC_TIMESTAMP(3)),
    ('MLC-BOOKS','PHYSICAL',1,1,'[
      {"attributeId":"author","name":"作者","kind":"basic","inputType":"text","required":true,"maxLength":64},
      {"attributeId":"publisher","name":"出版社","kind":"basic","inputType":"text","maxLength":64},
      {"attributeId":"isbn","name":"ISBN","kind":"basic","inputType":"text","maxLength":20},
      {"attributeId":"binding","name":"装帧","kind":"sale","inputType":"multi_select","maxValues":2,"options":[{"id":"paperback","label":"平装"},{"id":"hardback","label":"精装"}],"defaultValues":["paperback"]}
    ]','migration-000092',UTC_TIMESTAMP(3)),
    ('MLC-SNACK','PHYSICAL',1,1,'[
      {"attributeId":"origin","name":"产地","kind":"basic","inputType":"text","maxLength":64},
      {"attributeId":"shelf_life","name":"保质期","kind":"basic","inputType":"number","unit":"天","min":1,"max":3650},
      {"attributeId":"flavor","name":"口味","kind":"sale","inputType":"multi_select","allowCustom":true,"maxValues":12,"options":[{"id":"original","label":"原味"}],"defaultValues":["original"]},
      {"attributeId":"package","name":"包装","kind":"sale","inputType":"multi_select","maxValues":6,"options":[{"id":"single","label":"单件装"},{"id":"triple","label":"三件装"}],"defaultValues":["single"]}
    ]','migration-000092',UTC_TIMESTAMP(3)),
    ('MLC-MEMBER-CARD','MEMBERSHIP_CARD',1,1,'[
      {"attributeId":"benefits","name":"权益说明","kind":"basic","inputType":"textarea","required":true,"maxLength":512},
      {"attributeId":"membership_level","name":"会员等级","kind":"sale","inputType":"multi_select","required":true,"maxValues":2,"options":[{"id":"standard","label":"普通会员"},{"id":"premium","label":"高级会员"}],"defaultValues":["standard"]},
      {"attributeId":"duration","name":"有效期","kind":"sale","inputType":"multi_select","required":true,"maxValues":3,"options":[{"id":"d30","label":"30 天"},{"id":"d90","label":"90 天"},{"id":"d365","label":"365 天"}],"defaultValues":["d30"]}
    ]','migration-000092',UTC_TIMESTAMP(3));
