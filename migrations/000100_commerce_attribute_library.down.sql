-- 有管理员新建或修改过的字典不得删除，保留身份和审计。
CREATE TEMPORARY TABLE hg_commerce_0100_down_guard (
    blocked TINYINT NOT NULL COMMENT '1公共字典有运维写入或扩展授权，不能移除',
    CHECK (blocked=0)
);
INSERT INTO hg_commerce_0100_down_guard VALUES (
    EXISTS(SELECT 1 FROM commerce_attribute WHERE version<>1 OR LEFT(attribute_id,5)='ATTR_' LIMIT 1)
    OR EXISTS(SELECT 1 FROM iam_permissions p JOIN iam_role_permissions rp ON rp.permission_id=p.id
        JOIN iam_roles r ON r.id=rp.role_id WHERE r.role_code<>'super_admin'
        AND p.permission_code IN ('mall:attribute:read','mall:attribute:create','mall:attribute:update') LIMIT 1)
    OR EXISTS(SELECT 1 FROM iam_permissions p JOIN iam_binding_allowed_permissions ap ON ap.permission_id=p.id
        WHERE p.permission_code IN ('mall:attribute:read','mall:attribute:create','mall:attribute:update') LIMIT 1));
DROP TEMPORARY TABLE hg_commerce_0100_down_guard;
START TRANSACTION;
DELETE rp FROM iam_role_permissions rp JOIN iam_permissions p ON p.id=rp.permission_id
    JOIN iam_roles r ON r.id=rp.role_id AND r.role_code='super_admin'
WHERE p.permission_code IN ('mall:attribute:read','mall:attribute:create','mall:attribute:update');
DELETE FROM iam_permissions WHERE permission_code IN ('mall:attribute:read','mall:attribute:create','mall:attribute:update');
UPDATE iam_policy_revision SET revision=revision+1 WHERE id=1;
COMMIT;
DROP TABLE commerce_attribute_option;
DROP TABLE commerce_attribute;
DROP TABLE commerce_attribute_group;
