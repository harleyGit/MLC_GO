-- 只回退 000141 建立的兼容元数据。运营发布记录和新配置继续留在扩展结构中。
CREATE TEMPORARY TABLE hg_membership_config_rollback_guard (
    blocked TINYINT NOT NULL COMMENT '新等级或成长配置已落库时禁止回退',
    CHECK (blocked = 0)
);
INSERT INTO hg_membership_config_rollback_guard (blocked)
SELECT EXISTS(SELECT 1 FROM membership_config_releases WHERE config_type IN ('level','growth_rule') AND status <> 'legacy' LIMIT 1)
    OR EXISTS(SELECT 1 FROM membership_level_configs l WHERE NOT EXISTS (
        SELECT 1 FROM membership_config_releases r WHERE r.config_type='level' AND r.version=l.config_version AND r.status='legacy'
    ) LIMIT 1)
    OR EXISTS(SELECT 1 FROM membership_growth_rules g WHERE NOT EXISTS (
        SELECT 1 FROM membership_config_releases r WHERE r.config_type='growth_rule' AND r.version=g.rule_version AND r.status='legacy'
    ) LIMIT 1);
DROP TEMPORARY TABLE hg_membership_config_rollback_guard;

DROP TRIGGER hg_membership_rule_config_delete;
DROP TRIGGER hg_membership_rule_config_update;
DROP TRIGGER hg_membership_level_config_delete;
DROP TRIGGER hg_membership_level_config_update;
DROP TRIGGER hg_membership_legacy_release_delete;
DROP TRIGGER hg_membership_legacy_release_update;
DROP TRIGGER hg_membership_legacy_release_insert;
DELETE FROM membership_config_releases WHERE config_type IN ('level','growth_rule') AND status='legacy' AND author='migration-000141';

ALTER TABLE membership_config_releases
    DROP CHECK chk_membership_release_state,
    MODIFY COLUMN effective_at DATETIME(3) NOT NULL COMMENT '业务事件选用此版本的起点，UTC 毫秒，含该时刻',
    ADD CONSTRAINT chk_membership_release_state CHECK (
        (status IN ('draft','in_review','approved','rejected') AND published_at IS NULL AND disabled_at IS NULL)
        OR (status='published' AND published_at IS NOT NULL AND disabled_at IS NULL)
        OR (status='disabled' AND published_at IS NOT NULL AND disabled_at IS NOT NULL AND disabled_at >= published_at)
    );
