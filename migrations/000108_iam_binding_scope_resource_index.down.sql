-- 先回滚依赖精确索引的永久删除入口；撤销索引不会恢复已经删除的记录。
ALTER TABLE iam_user_role_bindings
    DROP INDEX idx_iam_binding_scope_resource,
    ALGORITHM=INPLACE, LOCK=NONE;
