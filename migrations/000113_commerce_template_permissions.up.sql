-- 独立模板权限；复制既有审核角色及其全局有限绑定的原有能力，之后可按职责独立收回。
START TRANSACTION;
INSERT INTO iam_permissions(permission_code,description,example_text) VALUES
    ('mall:template:read','读取类目属性模板及历史','核对类目当前发布版本及未发布草稿，不允许修改。'),
    ('mall:template:update','保存类目属性模板草稿','调整本类目属性绑定及规格约束，保存后不会影响线上。'),
    ('mall:template:validate','校验类目属性模板','只读编译继承属性、字典选项及商家发布表单。'),
    ('mall:template:publish','发布类目属性模板','对比差异后发布一个已保存的草稿修订，历史商品沿用原模板。'),
    ('mall:template:restore','恢复类目属性模板历史','配合模板编辑权限，将历史配置复制为新的待发布草稿。');

INSERT INTO iam_role_permissions(role_id,permission_id)
SELECT legacy.role_id, added.id
FROM iam_permissions reviewer JOIN iam_role_permissions legacy ON legacy.permission_id=reviewer.id
JOIN iam_permissions added ON added.permission_code IN
    ('mall:template:read','mall:template:update','mall:template:validate','mall:template:publish','mall:template:restore')
WHERE reviewer.permission_code='mall:merchant:review';

INSERT INTO iam_binding_allowed_permissions(binding_id,permission_id)
SELECT legacy.binding_id, added.id
FROM iam_permissions reviewer JOIN iam_binding_allowed_permissions legacy ON legacy.permission_id=reviewer.id
JOIN iam_user_role_bindings binding ON binding.id=legacy.binding_id AND binding.scope_type='global' AND binding.scope_id=''
JOIN iam_role_permissions role_grant ON role_grant.role_id=binding.role_id AND role_grant.permission_id=reviewer.id
JOIN iam_permissions added ON added.permission_code IN
    ('mall:template:read','mall:template:update','mall:template:validate','mall:template:publish','mall:template:restore')
WHERE reviewer.permission_code='mall:merchant:review';

UPDATE iam_policy_revision SET revision=revision+1 WHERE id=1;
COMMIT;
