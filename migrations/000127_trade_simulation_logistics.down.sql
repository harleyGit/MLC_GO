-- 仅允许尚无模拟运单及解封审计时回退；有履约事实时保留并前向修复。
DROP TABLE commerce_sim_receiver_access, commerce_sim_tracking, commerce_sim_shipment, commerce_sim_pickup_point;
ALTER TABLE commerce_sim_fulfillment DROP INDEX idx_commerce_sim_active_shop, DROP COLUMN refund_blocked, DROP COLUMN active_shipment_id;
