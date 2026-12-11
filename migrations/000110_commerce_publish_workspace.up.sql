CREATE TABLE commerce_publish_workspace (
    merchant_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '从已批准的登录商家取得；工作稿按店铺隔离',
    draft_key VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '空为本店新商品工作稿，非空为本人商品业务ID',
    revision INT UNSIGNED NOT NULL COMMENT '工作稿乐观锁，从1递增，清空时保留修订号',
    base_version BIGINT UNSIGNED NOT NULL COMMENT '从哪个商品写版本继续编辑；新商品为0',
    sections JSON NOT NULL COMMENT '工作台未完成输入，不用于审核运行、价格、库存或公开展示',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '最后保存时间，UTC毫秒',
    PRIMARY KEY (merchant_id,draft_key),
    CONSTRAINT chk_commerce_publish_workspace CHECK (revision>0 AND JSON_TYPE(sections)='OBJECT')
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='与可送审商品版本独立的可覆盖编辑工作稿';

ALTER TABLE commerce_product_version
    ADD COLUMN presentation_json JSON DEFAULT NULL COMMENT '版本化商品展示、媒体引用和售后说明；历史未装修版本为空';

ALTER TABLE commerce_media
    ADD COLUMN image_meta JSON DEFAULT NULL COMMENT '服务端校验的像素尺寸及衍生图地址和内部对象键；历史图片为空';

CREATE TABLE commerce_publication_receipt (
    product_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '已有商品业务ID，先通过店铺所有权校验',
    operation VARCHAR(12) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'submit、publish或unpublish',
    request_key VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '客户端幂等键，同商品同操作不可重复用于其他版本',
    expected_version BIGINT UNSIGNED NOT NULL COMMENT '命令请求期望的商品写版本',
    PRIMARY KEY (product_id,operation,request_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='与状态及Outbox提交在同一事务中的商品发布命令回执';
