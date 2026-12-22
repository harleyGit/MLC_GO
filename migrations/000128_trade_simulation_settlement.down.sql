-- 仅在尚无确认收货和结算记录时回退；产生财务事实后必须前向修复。
DROP TABLE commerce_sim_settlement;
ALTER TABLE commerce_sim_fulfillment DROP INDEX idx_commerce_sim_receipt_due, DROP COLUMN receipt_due_at,
    DROP COLUMN receipt_confirmed_at, DROP COLUMN receipt_retry_at, DROP COLUMN auto_confirm_at;
