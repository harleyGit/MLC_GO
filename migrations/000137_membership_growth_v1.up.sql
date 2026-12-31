-- 热表仅增补兼容列。旧数据以及旧版本继续写入的数据保留 NULL，避免推定历史顺序和业务日期。
ALTER TABLE membership_user_profiles
    ADD COLUMN ledger_seq BIGINT UNSIGNED NULL DEFAULT NULL COMMENT '最后一笔已编号成长流水的用户内序号，0 表示尚无流水，NULL 表示兼容期未编号',
    ALGORITHM=INSTANT;

ALTER TABLE membership_exp_ledgers
    ADD COLUMN seq BIGINT UNSIGNED NULL DEFAULT NULL COMMENT '本次变更的用户内递增流水序号，NULL 表示兼容期未编号',
    ADD COLUMN business_date DATE NULL DEFAULT NULL COMMENT '权威发生时间按 Asia/Shanghai 换算的业务日，NULL 表示兼容期未记录',
    ALGORITHM=INSTANT;

ALTER TABLE membership_daily_counters
    ADD COLUMN updated_at DATETIME(3) NULL DEFAULT NULL COMMENT '计数最近变更的 UTC 毫秒时刻，NULL 表示兼容期未记录',
    ALGORITHM=INSTANT;

-- 流水继续以原主键和用户流水索引分页，业务键仍由 (user_id, grant_key) 唯一约束。
-- seq 的唯一索引和时间游标索引需扫描既有流水，留待有界回填及独立的索引部署窗口。

-- MySQL 8.0 增加有效 CHECK 需要复制表，此操作只涉及版本配置小表，复制期间仍可读。
-- 生效起点沿用已有 effective_at，截止时刻为开区间。
ALTER TABLE membership_growth_rules
    ADD COLUMN end_at DATETIME(3) NULL DEFAULT NULL COMMENT '失效时间，UTC 毫秒，不包含该时刻；NULL 表示未单独指定截止时间',
    ADD COLUMN event_type VARCHAR(96) CHARACTER SET ascii COLLATE ascii_bin NULL DEFAULT NULL COMMENT '权威来源事件或内部命令名称，NULL 表示尚未绑定可信入口',
    ADD COLUMN source_type VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NULL DEFAULT NULL COMMENT '权威事实的来源类别，与流水来源类型同口径；NULL 表示尚未绑定',
    ADD COLUMN formula_type VARCHAR(20) CHARACTER SET ascii COLLATE ascii_bin NULL DEFAULT NULL COMMENT '奖励公式：fixed 固定，commerce_net_paid 按人民币净实付整数步长；NULL 为旧版本字段口径',
    ADD COLUMN dedup_policy VARCHAR(24) CHARACTER SET ascii COLLATE ascii_bin NULL DEFAULT NULL COMMENT '业务去重：user_date 用户业务日、user_lifetime 用户终身、source_id 原事实、source_date 原事实和业务日；NULL 为旧版本字段口径',
    ADD COLUMN policy_json JSON NULL COMMENT '发布版本的业务范围和风控策略对象，NULL 表示未记录扩展策略',
    ADD KEY idx_membership_rule_event_effective (event_type, effective_at DESC, rule_code, rule_version DESC),
    ADD CONSTRAINT chk_membership_rule_interval CHECK (end_at IS NULL OR end_at > effective_at),
    ADD CONSTRAINT chk_membership_rule_metadata CHECK (
        (formula_type IS NULL OR (formula_type = 'fixed' AND spend_step_cent = 0)
            OR (formula_type = 'commerce_net_paid' AND spend_step_cent > 0))
        AND (dedup_policy IS NULL OR dedup_policy IN ('user_date', 'user_lifetime', 'source_id', 'source_date'))
        AND (policy_json IS NULL OR JSON_TYPE(policy_json) = 'OBJECT')
    ),
    ALGORITHM=COPY, LOCK=SHARED;

ALTER TABLE membership_level_configs
    ADD COLUMN code VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NULL DEFAULT NULL COMMENT '等级稳定编码，初始 lv0 至 lv6；NULL 表示旧版本未记录编码',
    ADD COLUMN effective_at DATETIME(3) NULL DEFAULT NULL COMMENT '完整等级版本生效时刻，UTC 毫秒；NULL 表示旧版本仅记录当前指针，实际生效时间未知',
    ALGORITHM=INSTANT;

ALTER TABLE membership_level_configs
    ADD UNIQUE KEY uk_membership_level_code (config_version, code),
    ALGORITHM=INPLACE, LOCK=NONE;

CREATE TABLE membership_growth_grants (
    user_id VARCHAR(255) NOT NULL COMMENT '成长归属用户，与 users.user_id 的类型和排序规则一致',
    grant_key BINARY(32) NOT NULL COMMENT '该用户原授权的稳定业务去重摘要，不随流水归档删除',
    payload_hash BINARY(32) NOT NULL COMMENT '授权规范化负载摘要，用于判断同键不同内容',
    original_event_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '首次授权对应的权威事件标识',
    rule_code VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '授权使用的稳定成长规则编码',
    rule_version BIGINT UNSIGNED NOT NULL COMMENT '授权冻结的规则版本，从 1 开始',
    source_type VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '权威业务事实的来源类别',
    source_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '原业务对象的稳定标识，用于查找原授权',
    granted_exp BIGINT UNSIGNED NOT NULL COMMENT '原授权实际发放整数 EXP，允许因配额或公式为 0',
    reversed_exp BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '已累计撤销整数 EXP，0 表示尚未扣减',
    eligible_principal_cent BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '未扣单独报告退款前的合格商品本金，整数人民币分；非交易授权为 0',
    refund_baseline_cent BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '首次授权前已确认的累计退款，整数人民币分；非交易授权为 0',
    refund_cumulative_cent BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '最近已处理的累计退款，整数人民币分，至少为退款基线',
    refund_version BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '最近已处理的权威退款事实版本，0 表示未登记退款版本',
    ledger_seq BIGINT UNSIGNED NULL DEFAULT NULL COMMENT '授权流水的用户内序号，NULL 表示未关联已编号流水',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '原授权登记时间，UTC 毫秒',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '授权或退款水位最近变动时间，UTC 毫秒',
    PRIMARY KEY (user_id, grant_key),
    KEY idx_membership_growth_grant_source (user_id, source_type, source_id),
    CONSTRAINT chk_membership_growth_grant CHECK (
        rule_version > 0 AND reversed_exp <= granted_exp
        AND refund_baseline_cent <= refund_cumulative_cent AND refund_cumulative_cent <= eligible_principal_cent
        AND (ledger_seq IS NULL OR ledger_seq > 0)
    )
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='永久成长授权和退款水位，流水归档后保留授权去重';

CREATE TABLE membership_growth_reversals (
    user_id VARCHAR(255) NOT NULL COMMENT '冲正归属用户，与原授权的用户标识同口径',
    reversal_key BINARY(32) NOT NULL COMMENT '该用户冲正操作的稳定业务去重摘要',
    original_grant_key BINARY(32) NOT NULL COMMENT '同一用户的原授权业务键，跨冷热流水保留关联',
    source_refund_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL DEFAULT NULL COMMENT '原权威退款标识，非退款冲正或未提供标识时为 NULL',
    source_refund_version BIGINT UNSIGNED NULL DEFAULT NULL COMMENT '权威退款事实版本，未提供时为 NULL',
    delta BIGINT NOT NULL COMMENT '实际变更整数 EXP，扣减为负，未产生扣减的冲正事实为 0',
    ledger_seq BIGINT UNSIGNED NULL DEFAULT NULL COMMENT '冲正流水的用户内序号，NULL 表示未关联已编号流水',
    payload_hash BINARY(32) NOT NULL COMMENT '冲正规范化负载摘要，用于判断同键不同内容',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '冲正登记时间，UTC 毫秒',
    PRIMARY KEY (user_id, reversal_key),
    KEY idx_membership_growth_reversal_grant (user_id, original_grant_key),
    CONSTRAINT chk_membership_growth_reversal CHECK (
        reversal_key <> original_grant_key AND delta <= 0
        AND (source_refund_version IS NULL OR source_refund_version > 0)
        AND (ledger_seq IS NULL OR ledger_seq > 0)
    )
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='永久成长冲正事实，同用户按稳定操作键去重';

CREATE TABLE membership_checkins (
    user_id VARCHAR(255) NOT NULL COMMENT '签到所属用户，与 users.user_id 的类型和排序规则一致',
    business_date DATE NOT NULL COMMENT '按 Asia/Shanghai 划分的签到业务日，每人每日一行',
    reward_grant_key BINARY(32) NOT NULL COMMENT '当日签到奖励的稳定授权业务键',
    earned_exp BIGINT UNSIGNED NOT NULL COMMENT '每日签到实际发放的整数 EXP，不含单独发放的周期奖励',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '首次完成签到的 UTC 毫秒时刻',
    PRIMARY KEY (user_id, business_date)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='每日签到幂等事实和当日奖励结果';

CREATE TABLE membership_streaks (
    user_id VARCHAR(255) NOT NULL COMMENT '签到连续状态的权威用户标识，每人一行',
    last_checkin_date DATE NOT NULL COMMENT '最近一次完成签到的 Asia/Shanghai 业务日',
    streak_days INT UNSIGNED NOT NULL COMMENT '最近一次签到后的连续天数，单位日，从 1 开始',
    cycle_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '最近一次签到所属奖励周期的稳定标识',
    version BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '并发更新的状态版本，首次写入可为 0',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '连续签到状态最近变动时间，UTC 毫秒',
    PRIMARY KEY (user_id),
    CONSTRAINT chk_membership_streak CHECK (streak_days > 0 AND CHAR_LENGTH(cycle_id) > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='最近签到状态和连续奖励周期快照';

CREATE TABLE membership_backfill_checkpoints (
    job_name VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '有界回填任务标识，每个任务只有一个断点',
    target_id BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '本轮冻结的 users.id 上界，0 表示空范围',
    last_id BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '已提交处理的最大 users.id，0 表示从起点开始',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '最近一次提交断点的 UTC 毫秒时刻',
    PRIMARY KEY (job_name),
    CONSTRAINT chk_membership_backfill_checkpoint CHECK (CHAR_LENGTH(job_name) > 0 AND last_id <= target_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='用户档案分批回填的持久断点';

-- 仅补 000133 已发布的 7 个稳定编码。旧等级版本沿用原指针，不推定发布时间。
UPDATE membership_level_configs
SET code = CONCAT('lv', level)
WHERE config_version = 1 AND code IS NULL;

-- 为 000133 定义的规则编码补读描述，包含升级库中运营已定义的历史版本。保留原公式参数、去重口径、有效起点、启停和额度。
-- 点赞仍按视频 source_id 去重，交易仍按原订单 source_id 去重；签到的两个名称描述库内命令与里程碑。
-- 订单事件名对应既有订单事实的同步通知；授权仍在订单事务完成。尚未接入的来源保留 NULL。
UPDATE membership_growth_rules
SET event_type = CASE rule_code
        WHEN 'daily_checkin' THEN 'membership.checkin.requested'
        WHEN 'continuous_checkin' THEN 'membership.checkin.streak.achieved'
        WHEN 'video_like' THEN 'membership.growth.qualified'
        WHEN 'order_completed' THEN 'membership.growth.order_changed'
        ELSE NULL
    END,
    source_type = CASE rule_code
        WHEN 'daily_checkin' THEN 'CHECKIN'
        WHEN 'continuous_checkin' THEN 'CHECKIN'
        WHEN 'video_like' THEN 'VIDEO'
        WHEN 'order_completed' THEN 'ORDER'
        ELSE NULL
    END,
    formula_type = IF(spend_step_cent = 0, 'fixed', 'commerce_net_paid'),
    dedup_policy = CASE period_type
        WHEN 'DAILY' THEN 'user_date'
        WHEN 'LIFETIME' THEN 'user_lifetime'
        WHEN 'SOURCE' THEN 'source_id'
    END,
    policy_json = JSON_OBJECT('scope', 'platform')
WHERE rule_code IN ('daily_login', 'daily_checkin', 'profile_complete', 'identity_verified', 'video_watch', 'video_like',
        'video_comment', 'video_publish', 'order_completed', 'order_review', 'continuous_checkin', 'activity_completed')
    AND event_type IS NULL AND source_type IS NULL AND formula_type IS NULL AND dedup_policy IS NULL
    AND policy_json IS NULL AND end_at IS NULL;
