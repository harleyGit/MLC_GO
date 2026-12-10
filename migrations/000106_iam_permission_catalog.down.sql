USE HG_MLC_DB;

-- 只回退目录字段，不删除任何权限或角色关联。回退会丢失示例、条目来源及目录编辑版本，请先备份。
ALTER TABLE iam_permissions
    DROP COLUMN example_text,
    DROP COLUMN catalog_managed,
    DROP COLUMN catalog_version;
