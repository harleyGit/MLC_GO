-- 只允许没有售后、库存回补或账本事实的模拟库回退。
DROP TABLE commerce_sim_after_sale;
ALTER TABLE commerce_sim_order DROP CHECK chk_commerce_sim_refunded, DROP COLUMN refunded_quantity,
    DROP COLUMN refunded_minor, DROP COLUMN after_sale_id, DROP COLUMN after_sale_status;
