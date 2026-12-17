-- 仅登记权限。由 IAM 受控流程向获准角色授予，不默认开通任何用户。
START TRANSACTION;
INSERT INTO iam_permissions(permission_code,description,example_text) VALUES
    ('scan:job:process','上传本人扫描原件并生成私有结果','登录后主动点击云端，允许上传本人选择的输入并受扫描额度约束。'),
    ('scan:job:read','读取本人扫描作业和结果','仅能查询当前账号的任务及未到期结果。'),
    ('scan:job:delete','撤销本人扫描原件和作业','停止向本人发放云端结果，并登记原件及结果的回收。');
UPDATE iam_policy_revision SET revision=revision+1 WHERE id=1;
COMMIT;
