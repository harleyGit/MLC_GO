-- 永久删除作用域时按类型与资源 ID 点查任何历史绑定；不带 status，包含已撤销或已过期绑定。
-- 绑定表只建二级索引，不改写业务行；LOCK=NONE 不支持时应失败，发布前评估元数据锁和复制压力。
ALTER TABLE iam_user_role_bindings
    ADD INDEX idx_iam_binding_scope_resource (scope_type,scope_id),
    ALGORITHM=INPLACE, LOCK=NONE;
