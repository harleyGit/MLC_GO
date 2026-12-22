-- 仅登记能力，不创建角色绑定；隔离部署启用后通过 IAM 受控流程向指定作用域授予。
START TRANSACTION;
INSERT INTO iam_permissions(permission_code,description,example_text) VALUES
    ('mall:after_sale:review','处理授权店铺模拟售后','仅核验授权店铺的未发退款或已发退货凭证。'),
    ('mall:sim_trade:read','读取隔离模拟交易对账','查看订单、库存与模拟账本的不一致项。'),
    ('mall:sim_logistics:write','登记隔离模拟物流轨迹','仅为有效模拟运单确认揽收、运输、派送和签收。'),
    ('mall:sim_bank:read','查看隔离模拟银行卡及资金流水','只读取模拟账户与流水，访问记入审计。'),
    ('mall:sim_bank:request','发起隔离模拟银行操作申请','使用 MFA 发起开户策略、调账或冻结申请。'),
    ('mall:sim_bank:approve','审批他人的模拟银行操作','另一位获授权超级管理员完成 MFA 后才能审批。');
UPDATE iam_policy_revision SET revision=revision+1 WHERE id=1;
COMMIT;
