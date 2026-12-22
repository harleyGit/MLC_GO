-- 仅在隔离入口关闭且按 IAM 流程收回相应绑定后执行目录回退。
START TRANSACTION;
DELETE FROM iam_permissions WHERE permission_code IN (
    'mall:after_sale:review','mall:sim_trade:read','mall:sim_logistics:write',
    'mall:sim_bank:read','mall:sim_bank:request','mall:sim_bank:approve'
);
UPDATE iam_policy_revision SET revision=revision+1 WHERE id=1;
COMMIT;
