-- 下线读取场景表的版本并备份后再回退；不会删除媒体资产和会话。
START TRANSACTION;
DELETE rp FROM iam_role_permissions rp JOIN iam_permissions p ON p.id=rp.permission_id
WHERE p.permission_code IN ('media:scene:read','media:scene:write');
DELETE FROM iam_permissions WHERE permission_code IN ('media:scene:read','media:scene:write');
UPDATE iam_policy_revision SET revision=revision+1 WHERE id=1;
COMMIT;
DROP TABLE media_scenes;
