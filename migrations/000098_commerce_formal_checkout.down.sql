-- 若已有任何正式订单，此保护约束必定失败；不要丢弃正式扣款、拼单或退款历史。
ALTER TABLE commerce_order ADD CONSTRAINT chk_commerce_no_live_rollback CHECK (checkout_mode=0);
DROP TABLE commerce_checkout;
DROP TABLE commerce_group;
ALTER TABLE commerce_inventory_reservation
    MODIFY COLUMN status TINYINT NOT NULL DEFAULT 1 COMMENT '1已预占、2已释放、3支付确认后转已售',
    DROP CHECK chk_commerce_reservation_status,
    ADD CONSTRAINT chk_commerce_reservation_status CHECK (status IN (1,2,3));
ALTER TABLE commerce_order
    MODIFY COLUMN status TINYINT NOT NULL DEFAULT 1 COMMENT '1待付、2已付、3已发货、4完成、5关闭、6已退款',
    MODIFY COLUMN discount_cent BIGINT NOT NULL DEFAULT 0 COMMENT '平台店铺权益优惠金额，人民币分；旧订单保持零',
    DROP INDEX idx_commerce_mode_expiry,
    DROP CHECK chk_commerce_no_live_rollback,
    DROP CHECK chk_commerce_order_status,
    DROP COLUMN checkout_mode,
    ADD CONSTRAINT chk_commerce_order_status CHECK (status BETWEEN 1 AND 6);
