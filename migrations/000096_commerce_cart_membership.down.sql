-- 有折扣订单时旧金额约束不会通过；不得删除已成交订单来强制回退。
ALTER TABLE commerce_order
    DROP CHECK chk_commerce_order_amount,
    ADD CONSTRAINT chk_commerce_order_amount CHECK (unit_price_cent>0 AND total_cent=unit_price_cent*quantity),
    DROP INDEX idx_commerce_order_membership_discount,
    DROP COLUMN membership_grant_id,
    DROP COLUMN discount_cent;
DROP TABLE commerce_membership_grant;
DROP TABLE commerce_membership_order;
DROP TABLE commerce_membership_plan;
DROP TABLE commerce_cart_item;
