-- 扩大已有类目层级，不改类目主键或历史商品；资质类目及旧 M 币保持隔离。
ALTER TABLE commerce_category
    DROP CHECK chk_commerce_category_depth,
    MODIFY COLUMN depth TINYINT UNSIGNED NOT NULL COMMENT '类目树层级，1至5，根为1',
    ADD CONSTRAINT chk_commerce_category_depth CHECK (depth BETWEEN 1 AND 5),
    ADD COLUMN publish_enabled TINYINT NOT NULL DEFAULT 1 COMMENT 'CNY发布许可：1沿用普通类目规则，0仅用于导航，不能发布',
    ADD CONSTRAINT chk_commerce_category_publish CHECK (publish_enabled IN (0,1));

ALTER TABLE mall_merchant
    ADD COLUMN commerce_category_allowlist JSON DEFAULT NULL COMMENT 'CNY经营末级类目ID名单；NULL沿用普通类目准入，空数组禁止发布',
    ADD COLUMN commerce_category_policy_version INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '类目经营名单并发版本；0为未修改过',
    ADD CONSTRAINT chk_mall_merchant_commerce_categories CHECK (
        commerce_category_allowlist IS NULL OR (JSON_TYPE(commerce_category_allowlist)='ARRAY' AND JSON_LENGTH(commerce_category_allowlist)<=200));

-- 000092 已有十二个行业根；补齐四个，不改运营已有的同 ID 数据。
INSERT INTO commerce_category(id,depth,name,regulated,publish_enabled) VALUES
    ('HEALTH-0012',1,'健康护理',1,0),
    ('VIRT-0013',1,'虚拟商品',0,0),
    ('LOCAL-0015',1,'本地生活',0,0),
    ('GIFT-0016',1,'礼品定制',0,1)
ON DUPLICATE KEY UPDATE id=commerce_category.id;

-- 与 000092 的子节点合计覆盖 101 个二级类目。每组给出可独立扩展的三级起步节点。
-- 只在启用且没有任何版本商品引用的父节点下补种，不把历史商品的类目强制变成非末级。
SET @hg_commerce_category_seed = '[
 ["MLC-DIGITAL","PC","电脑办公","笔记本电脑"],["MLC-DIGITAL","TABLET","平板电脑","电子阅读器"],["MLC-DIGITAL","AV","影音设备","蓝牙耳机"],["MLC-DIGITAL","PHOTO","摄影摄像","数码相机"],["MLC-DIGITAL","GAME","游戏设备","游戏手柄"],["MLC-DIGITAL","WEAR","智能穿戴","智能手表"],["MLC-DIGITAL","NET","网络设备","路由器"],["MLC-DIGITAL","DISK","存储设备","固态硬盘"],
 ["MLC-APPLIANCE","FRIDGE","冰箱","对开门冰箱"],["MLC-APPLIANCE","WASHER","洗衣机","滚筒洗衣机"],["MLC-APPLIANCE","AC","空调","壁挂空调"],["MLC-APPLIANCE","TV","电视","液晶电视"],["MLC-APPLIANCE","CLEAN","清洁电器","吸尘器"],["MLC-APPLIANCE","CARE","个护电器","电吹风"],["MLC-APPLIANCE","WATER","净水饮水","净水器"],
 ["MLC-CLOTHING","WOMEN","女装","女式上衣"],["MLC-CLOTHING","KIDS","童装","儿童套装"],["MLC-CLOTHING","SHOES","鞋靴","休闲鞋"],["MLC-CLOTHING","BAGS","箱包","背包"],["MLC-CLOTHING","ACC","服饰配件","围巾"],["MLC-CLOTHING","INNER","内衣家居服","家居服"],
 ["MLC-BEAUTY","MAKEUP","彩妆","口红"],["MLC-BEAUTY","PERFUME","香水香氛","香水"],["MLC-BEAUTY","HAIR","洗发护发","洗发水"],["MLC-BEAUTY","BODY","身体护理","沐浴用品"],["MLC-BEAUTY","ORAL","口腔护理","牙刷"],["MLC-BEAUTY","TOOLS","美妆工具","化妆刷"],
 ["MLC-FOOD","DRINK","饮料","果汁"],["MLC-FOOD","GRAIN","粮油调味","大米"],["MLC-FOOD","FRUIT","水果","鲜果"],["MLC-FOOD","FRESH","冷链生鲜","冷冻食品"],["MLC-FOOD","BAKE","烘焙食品","饼干"],["MLC-FOOD","TEA","茶与咖啡","茶叶"],["MLC-FOOD","DRY","干货","干制菌菇"],
 ["MLC-HOME","FURNITURE","家具","沙发"],["MLC-HOME","LIGHT","灯具","台灯"],["MLC-HOME","BED","床品","床单"],["MLC-HOME","COOK","厨具","炊具"],["MLC-HOME","REMODEL","装修材料","装饰板"],["MLC-HOME","BATH","卫浴","卫浴配件"],["MLC-HOME","TEXTILE","家居织物","窗帘"],
 ["MLC-BABY","MILK","母婴食品","辅食用品"],["MLC-BABY","DIAPER","纸尿裤","婴儿纸尿裤"],["MLC-BABY","STROLLER","童车","婴儿推车"],["MLC-BABY","FEED","喂养用品","餐具"],["MLC-BABY","CARE","婴童护理","护理工具"],["MLC-BABY","SAFETY","儿童安全","防撞用品"],
 ["MLC-SPORT","BALL","球类运动","篮球"],["MLC-SPORT","OUTDOOR","户外装备","帐篷"],["MLC-SPORT","CYCLING","骑行用品","头盔"],["MLC-SPORT","SWIM","水上运动","泳镜"],["MLC-SPORT","PROTECT","运动防护","护膝"],
 ["MLC-AUTO","ELECTRIC","车载设备","行车记录仪"],["MLC-AUTO","PARTS","汽车配件","雨刮"],["MLC-AUTO","INTERIOR","内饰用品","脚垫"],["MLC-AUTO","EXTERIOR","外饰用品","车身装饰"],["MLC-AUTO","TOOLS","应急工具","车载工具"],
 ["MLC-BOOK","TEXTBOOK","教材教辅","教辅参考"],["MLC-BOOK","STATIONERY","学生文具","书写工具"],["MLC-BOOK","OFFICE","办公用品","文件夹"],["MLC-BOOK","ART","美术用品","画笔"],["MLC-BOOK","PAPER","纸本用品","笔记本"],
 ["MLC-PET","FOOD","宠物食品","宠物主粮"],["MLC-PET","TOYS","宠物玩具","互动玩具"],["MLC-PET","CLEAN","宠物清洁","宠物清洁用具"],["MLC-PET","TRAVEL","宠物出行","牵引用品"],["MLC-PET","HOME","宠物居所","宠物窝"],
 ["HEALTH-0012","CARE","日常护理","护理用品"],["HEALTH-0012","MONITOR","健康设备","健康监测设备"],["HEALTH-0012","RECOVER","康复辅助","康复用品"],["HEALTH-0012","PROTECT","防护用品","个人防护"],["HEALTH-0012","WELLNESS","健康管理","健康管理用品"],
 ["VIRT-0013","LICENSE","软件授权","应用许可"],["VIRT-0013","CODE","数字兑换","电子兑换凭证"],["VIRT-0013","CONTENT","数字内容","数字资料"],["VIRT-0013","ONLINE","线上服务","线上服务权益"],
 ["MLC-MEMBERSHIP","DISCOUNT","折扣卡","店铺折扣卡"],["MLC-MEMBERSHIP","BENEFITS","权益包","店铺权益包"],["MLC-MEMBERSHIP","MULTI","次数卡","店铺次数卡"],
 ["LOCAL-0015","HOME","家政","到家清洁"],["LOCAL-0015","WASH","洗护","衣物洗护"],["LOCAL-0015","REPAIR","维修","上门维修"],["LOCAL-0015","STORE","到店服务","到店体验"],["LOCAL-0015","APPOINT","预约服务","预约套餐"],
 ["GIFT-0016","BOX","礼盒","节日礼盒"],["GIFT-0016","PERSONAL","定制周边","刻字纪念品"],["GIFT-0016","BUSINESS","企业礼品","商务礼盒"],["GIFT-0016","PACK","礼品包装","包装用品"],["GIFT-0016","SOUVENIR","纪念品","纪念摆件"]
]';
INSERT INTO commerce_category(id,parent_id,depth,name,regulated,publish_enabled)
SELECT CONCAT(s.root,'-',s.code),p.id,2,s.name,
    IF(s.root IN ('HEALTH-0012','MLC-FOOD','MLC-BEAUTY') OR (s.root='MLC-BABY' AND s.code='MILK'),1,p.regulated),
    IF(s.root IN ('HEALTH-0012','VIRT-0013','LOCAL-0015'),0,p.publish_enabled)
FROM JSON_TABLE(@hg_commerce_category_seed, '$[*]' COLUMNS(root VARCHAR(64) PATH '$[0]',code VARCHAR(24) PATH '$[1]',name VARCHAR(64) PATH '$[2]')) s
JOIN commerce_category p ON p.id=CONVERT(s.root USING ascii) COLLATE ascii_bin AND p.depth=1 AND p.status=1
WHERE NOT EXISTS(SELECT 1 FROM commerce_product WHERE category_id=p.id)
  AND NOT EXISTS(SELECT 1 FROM commerce_product_version WHERE category_id=p.id)
  AND NOT EXISTS(SELECT 1 FROM commerce_category c WHERE c.parent_id=p.id AND CAST(c.name AS BINARY)=CAST(s.name AS BINARY))
ON DUPLICATE KEY UPDATE id=commerce_category.id;

INSERT INTO commerce_category(id,parent_id,depth,name,regulated,publish_enabled)
SELECT CONCAT(s.root,'-',s.code,'-01'),p.id,3,s.name,p.regulated,p.publish_enabled
FROM JSON_TABLE(@hg_commerce_category_seed, '$[*]' COLUMNS(root VARCHAR(64) PATH '$[0]',code VARCHAR(24) PATH '$[1]',name VARCHAR(64) PATH '$[3]')) s
JOIN commerce_category p ON p.id=CONVERT(CONCAT(s.root,'-',s.code) USING ascii) COLLATE ascii_bin AND p.depth=2 AND p.status=1
WHERE NOT EXISTS(SELECT 1 FROM commerce_product WHERE category_id=p.id)
  AND NOT EXISTS(SELECT 1 FROM commerce_product_version WHERE category_id=p.id)
  AND NOT EXISTS(SELECT 1 FROM commerce_category c WHERE c.parent_id=p.id AND CAST(c.name AS BINARY)=CAST(s.name AS BINARY))
ON DUPLICATE KEY UPDATE id=commerce_category.id;
SET @hg_commerce_category_seed = NULL;

-- 三级种子补齐主要路径，沿用已有智能手机、T 恤、店铺会员卡的稳定 ID。
INSERT INTO commerce_category(id,parent_id,depth,name,regulated,publish_enabled)
SELECT s.id,p.id,3,s.name,p.regulated,p.publish_enabled
FROM JSON_TABLE('[
 ["MLC-FEATURE-PHONE","MLC-MOBILE","功能手机"],["MLC-MOBILE-ACC","MLC-MOBILE","手机配件"],
 ["MLC-LAPTOP","MLC-DIGITAL-PC","笔记本电脑"],["MLC-DESKTOP","MLC-DIGITAL-PC","台式电脑"],["MLC-DISPLAY","MLC-DIGITAL-PC","显示器"],
 ["MLC-EREADER","MLC-DIGITAL-TABLET","电子阅读器"],["MLC-EARPHONE","MLC-DIGITAL-AV","蓝牙耳机"],["MLC-SPEAKER","MLC-DIGITAL-AV","音响设备"],
 ["MLC-COOKER","MLC-KITCHEN","电饭煲"],["MLC-BEAUTY-LIP","MLC-BEAUTY-MAKEUP","口红"],
 ["MLC-HOME-SOFA","MLC-HOME-FURNITURE","沙发"],["MLC-SPORT-TENT","MLC-SPORT-OUTDOOR","帐篷"],
 ["MLC-BABY-PUZZLE","MLC-TOYS","拼图玩具"],["MLC-AUTO-DVR","MLC-AUTO-ELECTRIC","行车记录仪"],
 ["MLC-PET-LEASH","MLC-PET-TRAVEL","牵引用品"],["MLC-HEALTH-MONITOR","HEALTH-0012-MONITOR","健康监测设备"],
 ["MLC-DIGITAL-LICENSE","VIRT-0013-LICENSE","应用许可"],["MLC-LOCAL-CLEAN","LOCAL-0015-HOME","到家清洁"],
 ["MLC-DISCOUNT-CARD","MLC-MEMBERSHIP-DISCOUNT","店铺折扣卡"],["MLC-GIFT-ENGRAVE","GIFT-0016-PERSONAL","刻字纪念品"]
]', '$[*]' COLUMNS(id VARCHAR(64) PATH '$[0]',parent VARCHAR(64) PATH '$[1]',name VARCHAR(64) PATH '$[2]')) s
JOIN commerce_category p ON p.id=CONVERT(s.parent USING ascii) COLLATE ascii_bin AND p.depth=2 AND p.status=1
WHERE NOT EXISTS(SELECT 1 FROM commerce_product WHERE category_id=p.id)
  AND NOT EXISTS(SELECT 1 FROM commerce_product_version WHERE category_id=p.id)
  AND NOT EXISTS(SELECT 1 FROM commerce_category c WHERE c.parent_id=p.id AND CAST(c.name AS BINARY)=CAST(s.name AS BINARY))
ON DUPLICATE KEY UPDATE id=commerce_category.id;
