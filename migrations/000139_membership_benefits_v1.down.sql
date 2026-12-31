-- 仅限独立测试库。新业务事实、运营配置或非兼容收件箱记录存在时，由临时主键冲突在首条业务 DDL 前中止。
CREATE TEMPORARY TABLE hg_membership_benefit_v1_rollback_guard (
    id TINYINT UNSIGNED NOT NULL PRIMARY KEY COMMENT '独立回退检查标记，重复写入1中止回退'
);
INSERT INTO hg_membership_benefit_v1_rollback_guard (id) VALUES (1);
INSERT INTO hg_membership_benefit_v1_rollback_guard (id)
SELECT 1 WHERE
    EXISTS (SELECT 1 FROM membership_benefit_usage_ledgers)
    OR EXISTS (SELECT 1 FROM membership_benefit_usages)
    OR EXISTS (SELECT 1 FROM membership_user_benefits)
    OR EXISTS (SELECT 1 FROM membership_benefit_period_grants)
    OR EXISTS (SELECT 1 FROM membership_exception_cases)
    OR EXISTS (SELECT 1 FROM membership_admin_audits)
    OR EXISTS (SELECT 1 FROM membership_archive_manifests)
    OR EXISTS (SELECT 1 FROM membership_config_releases WHERE release_id <> 'membership-benefits-v1'
        OR config_type <> 'benefit' OR version <> 1 OR status <> 'draft' OR revision <> 1)
    OR EXISTS (SELECT 1 FROM membership_event_inbox WHERE consumer_name <> 'membership_growth' OR status <> 'processed'
        OR payload_hash IS NOT NULL OR processed_at IS NOT NULL OR topic IS NOT NULL OR partition_id IS NOT NULL OR offset_id IS NOT NULL);
DROP TEMPORARY TABLE hg_membership_benefit_v1_rollback_guard;

-- 保留旧成长事件和原主键，先删除依赖扩展列的触发器与索引，再移除兼容列。
DROP TRIGGER hg_membership_inbox_update;
DROP TRIGGER hg_membership_inbox_insert;
ALTER TABLE membership_event_inbox
    DROP INDEX idx_membership_inbox_processed,
    DROP PRIMARY KEY,
    ADD PRIMARY KEY (user_id,event_id),
    ALGORITHM=INPLACE, LOCK=NONE;
ALTER TABLE membership_event_inbox
    DROP COLUMN offset_id,
    DROP COLUMN partition_id,
    DROP COLUMN topic,
    DROP COLUMN processed_at,
    DROP COLUMN status,
    DROP COLUMN payload_hash,
    DROP COLUMN consumer_name,
    ALGORITHM=INSTANT;

-- MySQL 删除表时一并删除其触发器，先移除引用端再移除被引用端。
DROP TABLE membership_benefit_usage_ledgers;
DROP TABLE membership_benefit_usages;
DROP TABLE membership_user_benefits;
DROP TABLE membership_benefit_period_grants;
DROP TABLE membership_benefit_bindings;
DROP TABLE membership_benefit_configs;
DROP TABLE membership_config_releases;
DROP TABLE membership_exception_cases;
DROP TABLE membership_admin_audits;
DROP TABLE membership_archive_manifests;
