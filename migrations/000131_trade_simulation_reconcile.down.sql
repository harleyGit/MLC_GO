-- 对账工单已经写入后按前向修复流程保留历史；此 down 只用于未使用的隔离验证库。
ALTER TABLE commerce_sim_after_sale DROP KEY idx_commerce_sim_sale_order_result;
DROP TABLE commerce_sim_reconcile_case;
DROP TABLE commerce_sim_reconcile_cursor;
