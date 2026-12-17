-- 停止扫描入口并按 IAM 流程收回新增权限的有效绑定后，再删除目录条目。
START TRANSACTION;
DELETE FROM iam_permissions WHERE permission_code IN ('scan:job:process','scan:job:read','scan:job:delete');
UPDATE iam_policy_revision SET revision=revision+1 WHERE id=1;
COMMIT;
