CREATE TABLE membership_level_configs (
    config_version BIGINT UNSIGNED NOT NULL COMMENT '等级配置版本，发布后保留历史快照',
    level TINYINT UNSIGNED NOT NULL COMMENT '成长等级，0至6',
    level_name VARCHAR(64) NOT NULL COMMENT '该版本的等级展示名称',
    minimum_experience BIGINT UNSIGNED NOT NULL COMMENT '进入等级所需累计成长值，整数 EXP',
    PRIMARY KEY (config_version, level),
    UNIQUE KEY uk_membership_level_threshold (config_version, minimum_experience),
    CONSTRAINT chk_membership_level CHECK (config_version > 0 AND level <= 6 AND (level = 0) = (minimum_experience = 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='版本化平台成长等级门槛';

CREATE TABLE membership_level_current (
    id TINYINT UNSIGNED NOT NULL COMMENT '生效版本指针，固定为1',
    config_version BIGINT UNSIGNED NOT NULL COMMENT '当前生效的完整等级配置版本',
    PRIMARY KEY (id),
    CONSTRAINT chk_membership_level_current CHECK (id = 1 AND config_version > 0)
) ENGINE=InnoDB COMMENT='平台成长等级生效版本';

CREATE TABLE membership_growth_rules (
    rule_code VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '稳定成长规则编码，版本变化不重置业务幂等范围',
    rule_version BIGINT UNSIGNED NOT NULL COMMENT '规则不可变快照版本，从1开始',
    rule_name VARCHAR(64) NOT NULL COMMENT '成长任务展示名称',
    reward_exp BIGINT UNSIGNED NOT NULL COMMENT '每次固定奖励或每消费单位奖励，整数 EXP',
    spend_step_cent BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '按消费奖励时的人民币分步长，0 表示固定奖励',
    period_type VARCHAR(12) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'DAILY 按业务日，LIFETIME 终身一次，SOURCE 按稳定业务来源',
    max_daily_count SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '每个业务日成功奖励次数上限，0 无该项上限',
    max_daily_exp BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '每个业务日发放 EXP 上限，0 无该项上限',
    enabled BOOLEAN NOT NULL COMMENT '1 可发放，0 停发，历史流水仍可冲正',
    effective_at DATETIME(3) NOT NULL COMMENT '版本生效起点，UTC 毫秒，包含该时刻',
    PRIMARY KEY (rule_code, rule_version),
    KEY idx_membership_rule_effective (rule_code, effective_at DESC, rule_version DESC),
    CONSTRAINT chk_membership_growth_rule CHECK (
        rule_version > 0 AND period_type IN ('DAILY','LIFETIME','SOURCE') AND enabled IN (0,1)
        AND (enabled = 0 OR reward_exp > 0)
    )
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='已发布成长规则，使用新版本启停和冻结奖励口径';

CREATE TABLE membership_user_profiles (
    user_id VARCHAR(255) NOT NULL COMMENT '权威 users.user_id，长度和排序规则与身份表一致',
    experience BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '可用累计成长值，非负整数 EXP',
    level TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '最近一次写入按当时配置得出的等级，范围0至6',
    level_config_version BIGINT UNSIGNED NOT NULL COMMENT '最近一次成长写入使用的等级配置版本',
    version BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '每次有效成长变动递增的用户版本，0 表示初始档案',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '档案建立时间，UTC 毫秒',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '最近一次有效成长变动时间，UTC 毫秒',
    PRIMARY KEY (user_id),
    CONSTRAINT chk_membership_profile CHECK (level <= 6 AND level_config_version > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='已初始化用户的成长快照，不保存付费身份或 IAM 角色';

CREATE TABLE membership_exp_ledgers (
    ledger_id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '本库不可变流水序号，作为本人流水游标',
    user_id VARCHAR(255) NOT NULL COMMENT '成长变更所属用户，和档案使用相同标识',
    event_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '首次提交的可信事件或检查点标识',
    grant_key BINARY(32) NOT NULL COMMENT '规范化规则及业务周期或来源的业务幂等摘要',
    rule_code VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '本次变更匹配的稳定规则编码',
    rule_version BIGINT UNSIGNED NOT NULL COMMENT '本次使用的不可变规则版本',
    source_type VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '业务来源类别，供用户说明与对账',
    source_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '原业务对象或事件的稳定标识，不保存个人资料',
    delta BIGINT NOT NULL COMMENT '实际变更的整数 EXP，冲正为负，可记录上限拦截的零变更',
    balance_before BIGINT UNSIGNED NOT NULL COMMENT '变更前累计整数 EXP',
    balance_after BIGINT UNSIGNED NOT NULL COMMENT '变更后累计整数 EXP',
    level_before TINYINT UNSIGNED NOT NULL COMMENT '变更前等级，0至6',
    level_after TINYINT UNSIGNED NOT NULL COMMENT '变更后等级，0至6',
    occurred_at DATETIME(3) NOT NULL COMMENT '权威业务发生时间，UTC 毫秒',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '流水写入时间，UTC 毫秒',
    PRIMARY KEY (ledger_id),
    UNIQUE KEY uk_membership_exp_grant (user_id, grant_key),
    KEY idx_membership_exp_user_page (user_id, ledger_id DESC),
    CONSTRAINT chk_membership_exp_levels CHECK (level_before <= 6 AND level_after <= 6 AND rule_version > 0),
    CONSTRAINT chk_membership_exp_balance CHECK (CAST(balance_before AS DECIMAL(21,0)) + delta = balance_after)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='追加式成长流水及业务奖励去重，退款或撤销写入独立冲正';

CREATE TABLE membership_daily_counters (
    user_id VARCHAR(255) NOT NULL COMMENT '成长计数所属用户',
    business_date DATE NOT NULL COMMENT '按会员业务时区换算后的日期',
    rule_code VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '规则稳定编码，同日切换版本仍共享计数',
    grant_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '该规则当日成功奖励笔数',
    earned_exp BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '该规则当日发放的整数 EXP，不因退款释放日限额',
    PRIMARY KEY (user_id, business_date, rule_code)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='按用户、业务日及规则维护的权威奖励计数';

CREATE TABLE membership_event_inbox (
    user_id VARCHAR(255) NOT NULL COMMENT '事件受影响用户，作为业务归属和后续分片键',
    event_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '可信生产者的持久化事件标识，重复投递保持一致',
    grant_key BINARY(32) NOT NULL COMMENT '本事件对应的成长业务幂等摘要，重放时核对事件身份',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '与成长变更同事务持久化的 UTC 毫秒时刻',
    PRIMARY KEY (user_id, event_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='会员成长事件接收去重，写入成功后才允许确认消息';

INSERT INTO membership_level_configs (config_version, level, level_name, minimum_experience) VALUES
    (1, 0, '初始用户', 0), (1, 1, '新星用户', 100), (1, 2, '活跃用户', 500),
    (1, 3, '进阶用户', 1500), (1, 4, '资深用户', 5000), (1, 5, '精英用户', 15000), (1, 6, '荣耀用户', 50000);
INSERT INTO membership_level_current (id, config_version) VALUES (1, 1);

INSERT INTO membership_growth_rules
    (rule_code, rule_version, rule_name, reward_exp, spend_step_cent, period_type, max_daily_count, max_daily_exp, enabled, effective_at)
VALUES
    ('daily_login', 1, '每日首次登录', 5, 0, 'DAILY', 1, 5, TRUE, '1970-01-01 00:00:00.000'),
    ('daily_checkin', 1, '每日签到', 5, 0, 'DAILY', 1, 5, TRUE, '1970-01-01 00:00:00.000'),
    ('profile_complete', 1, '完善个人资料', 30, 0, 'LIFETIME', 0, 0, TRUE, '1970-01-01 00:00:00.000'),
    ('identity_verified', 1, '实名认证', 50, 0, 'LIFETIME', 0, 0, TRUE, '1970-01-01 00:00:00.000'),
    ('video_watch', 1, '有效观看视频', 5, 0, 'SOURCE', 2, 10, TRUE, '1970-01-01 00:00:00.000'),
    ('video_like', 1, '有效点赞视频', 1, 0, 'SOURCE', 5, 5, TRUE, '1970-01-01 00:00:00.000'),
    ('video_comment', 1, '有效视频评论', 2, 0, 'SOURCE', 5, 10, TRUE, '1970-01-01 00:00:00.000'),
    ('video_publish', 1, '审核通过的视频', 20, 0, 'SOURCE', 3, 60, TRUE, '1970-01-01 00:00:00.000'),
    ('order_completed', 1, '完成商品交易', 1, 1000, 'SOURCE', 0, 200, TRUE, '1970-01-01 00:00:00.000'),
    ('order_review', 1, '有效商品评价', 5, 0, 'SOURCE', 4, 20, TRUE, '1970-01-01 00:00:00.000'),
    ('continuous_checkin', 1, '连续签到七天', 20, 0, 'SOURCE', 1, 20, TRUE, '1970-01-01 00:00:00.000'),
    ('activity_completed', 1, '完成运营活动', 0, 0, 'SOURCE', 0, 0, FALSE, '1970-01-01 00:00:00.000');
