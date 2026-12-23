-- 仅由本地 debug 运维执行。调用方先核实数据库、阶段和无正式收款，再传入本机 @hg_deployment。
-- 仅为内置全局超管补足三个后台入口。操作审批、商家范围和普通管理员授权保持独立。
START TRANSACTION;
SET @hg_role = NULL;
SELECT id INTO @hg_role FROM iam_roles WHERE role_code='super_admin' AND built_in=1 AND status=1 FOR UPDATE;
SET @hg_ready = @hg_role IS NOT NULL AND @hg_deployment REGEXP '^[A-Za-z0-9_-]{16,64}$'
    AND EXISTS(SELECT 1 FROM schema_migrations WHERE version>=131 AND dirty=0)
    AND (SELECT COUNT(*) FROM iam_permissions WHERE permission_code IN
        ('mall:sim_bank:read','mall:sim_logistics:write','mall:sim_trade:read'))=3;
INSERT INTO commerce_sim_deployment(id,deployment_id,environment)
SELECT 1,@hg_deployment,'debug' FROM iam_roles r LEFT JOIN commerce_sim_deployment d ON d.id=1
WHERE r.id=@hg_role AND @hg_ready AND d.id IS NULL;
SET @hg_registered = @hg_ready AND EXISTS(SELECT 1 FROM commerce_sim_deployment
    WHERE id=1 AND environment='debug' AND deployment_id=BINARY @hg_deployment);
INSERT INTO iam_role_permissions(role_id,permission_id)
SELECT @hg_role,p.id FROM iam_permissions p
LEFT JOIN iam_role_permissions rp ON rp.role_id=@hg_role AND rp.permission_id=p.id
WHERE @hg_registered AND p.permission_code IN ('mall:sim_bank:read','mall:sim_logistics:write','mall:sim_trade:read')
    AND rp.permission_id IS NULL;
SET @hg_added = ROW_COUNT();
UPDATE iam_roles SET version=version+1 WHERE id=@hg_role AND @hg_added>0;
UPDATE iam_policy_revision SET revision=revision+1 WHERE id=1 AND @hg_added>0;
INSERT INTO iam_audit_logs(actor_user_id,action,target_type,target_id,request_id,detail)
SELECT 'debug-deployment','iam.role.permissions.debug_trade','role',@hg_role,UUID(),
    JSON_OBJECT('environment','debug','added',@hg_added,'role','super_admin') WHERE @hg_added>0;
COMMIT;
SELECT @hg_registered AS debug_registered,@hg_added AS added_permissions;
