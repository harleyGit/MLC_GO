USE HG_MLC_DB;

-- 只增加管理元数据：旧权限保留原编码、描述和角色关联，且不通过后台删除。
ALTER TABLE iam_permissions
    ADD COLUMN example_text VARCHAR(512) NOT NULL DEFAULT '' COMMENT '帮助管理员理解的纯文本使用场景示例，空串表示未填写',
    ADD COLUMN catalog_managed TINYINT(1) NOT NULL DEFAULT 0 COMMENT '条目来源：0 由发布维护，1 由后台权限目录创建',
    ADD COLUMN catalog_version BIGINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '目录编辑版本，从 1 开始，保存说明时递增，与授权策略版本无关',
    ALGORITHM=INSTANT;
