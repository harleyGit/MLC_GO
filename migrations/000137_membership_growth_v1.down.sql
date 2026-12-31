-- 仅供已停止写入且尚未采用新列的回滚演练。采用新结构后回退应用版本并保留扩展。
-- 新事实表已有记录时，在任何持久 DDL 前停止，保留永久幂等记录和签到状态。
CREATE TEMPORARY TABLE hg_membership_growth_v1_down_guard (
    blocked TINYINT NOT NULL COMMENT '1 表示新事实表非空，禁止移除新结构',
    CHECK (blocked = 0)
);
INSERT INTO hg_membership_growth_v1_down_guard (blocked)
SELECT EXISTS(SELECT 1 FROM membership_growth_grants LIMIT 1)
    OR EXISTS(SELECT 1 FROM membership_growth_reversals LIMIT 1)
    OR EXISTS(SELECT 1 FROM membership_checkins LIMIT 1)
    OR EXISTS(SELECT 1 FROM membership_streaks LIMIT 1);
DROP TEMPORARY TABLE hg_membership_growth_v1_down_guard;

-- 回填断点可以重建，已初始化的档案仍由原主键保护并保留。
DROP TABLE membership_backfill_checkpoints;
DROP TABLE membership_streaks;
DROP TABLE membership_checkins;
DROP TABLE membership_growth_reversals;
DROP TABLE membership_growth_grants;

ALTER TABLE membership_level_configs
    DROP KEY uk_membership_level_code,
    ALGORITHM=INPLACE, LOCK=NONE;

ALTER TABLE membership_level_configs
    DROP COLUMN effective_at,
    DROP COLUMN code,
    ALGORITHM=INSTANT;

ALTER TABLE membership_growth_rules
    DROP CHECK chk_membership_rule_metadata,
    DROP CHECK chk_membership_rule_interval,
    DROP KEY idx_membership_rule_event_effective,
    DROP COLUMN policy_json,
    DROP COLUMN dedup_policy,
    DROP COLUMN formula_type,
    DROP COLUMN source_type,
    DROP COLUMN event_type,
    DROP COLUMN end_at,
    ALGORITHM=COPY, LOCK=SHARED;

ALTER TABLE membership_daily_counters
    DROP COLUMN updated_at,
    ALGORITHM=INSTANT;

ALTER TABLE membership_exp_ledgers
    DROP COLUMN business_date,
    DROP COLUMN seq,
    ALGORITHM=INSTANT;

ALTER TABLE membership_user_profiles
    DROP COLUMN ledger_seq,
    ALGORITHM=INSTANT;
