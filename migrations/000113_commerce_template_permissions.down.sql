-- 回退会让旧应用重新按商城审核权限判断模板操作；仅在确认角色策略后执行。
START TRANSACTION;
DELETE allowed FROM iam_binding_allowed_permissions allowed JOIN iam_permissions p ON p.id=allowed.permission_id
WHERE p.permission_code IN ('mall:template:read','mall:template:update','mall:template:validate','mall:template:publish','mall:template:restore');
DELETE granted FROM iam_role_permissions granted JOIN iam_permissions p ON p.id=granted.permission_id
WHERE p.permission_code IN ('mall:template:read','mall:template:update','mall:template:validate','mall:template:publish','mall:template:restore');
DELETE FROM iam_permissions
WHERE permission_code IN ('mall:template:read','mall:template:update','mall:template:validate','mall:template:publish','mall:template:restore');
UPDATE iam_policy_revision SET revision=revision+1 WHERE id=1;
COMMIT;
