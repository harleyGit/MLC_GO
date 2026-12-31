-- 权益实例、周期发放和核销记录按 users.user_id 共址。跨域资格、支付、券库存和配置审批仍由原服务核验。
-- 领域事件沿用 outbox_events；审批、MFA 和权限沿用 IAM。这里存会员领域的证据与引用。
CREATE TABLE membership_config_releases (
    release_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '配置发布批次的稳定业务 ID',
    config_type VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '配置领域编码，例如 benefit、level、growth_rule 或 plan',
    version BIGINT UNSIGNED NOT NULL COMMENT '该领域的配置内容版本，从1开始',
    revision BIGINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '发布记录的并发控制版本，每次状态变更递增',
    status VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT 'draft' COMMENT '草稿 draft、审核中 in_review、通过 approved、拒绝 rejected、已发布 published、停用 disabled',
    effective_at DATETIME(3) NOT NULL COMMENT '业务事件选用此版本的起点，UTC 毫秒，含该时刻',
    author VARCHAR(255) NOT NULL COMMENT '配置申请人的权威用户 ID，迁移示例使用迁移标识',
    approver VARCHAR(255) DEFAULT NULL COMMENT '审批人的权威用户 ID，未裁决为空，不得与申请人相同',
    approval_id BIGINT UNSIGNED DEFAULT NULL COMMENT '已有 IAM 审批记录 ID，未提审为空',
    scope_type VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT 'global' COMMENT '服务端授权的 IAM 作用域类型，平台级使用 global',
    scope_id VARCHAR(64) NOT NULL DEFAULT '' COMMENT '服务端核验的 IAM 作用域 ID，global 使用空串',
    checksum BINARY(32) NOT NULL COMMENT '完整版本配置发布包的 SHA-256 摘要，32 字节',
    published_at DATETIME(3) DEFAULT NULL COMMENT '发布动作完成时刻，UTC 毫秒，未发布为空',
    disabled_at DATETIME(3) DEFAULT NULL COMMENT '停止选择此版本的时刻，UTC 毫秒，未停用为空',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '发布记录建立时间，UTC 毫秒',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '发布记录最近修改时间，UTC 毫秒',
    PRIMARY KEY (release_id),
    UNIQUE KEY uk_membership_config_release_version (config_type,version),
    KEY idx_membership_config_release_effective (config_type,status,effective_at,version),
    CONSTRAINT chk_membership_release_identity CHECK (release_id <> '' AND config_type <> '' AND version > 0 AND revision > 0 AND author <> ''),
    CONSTRAINT chk_membership_release_scope CHECK (scope_type <> '' AND ((scope_type = 'global') = (scope_id = ''))),
    CONSTRAINT chk_membership_release_approval CHECK (
        (approval_id IS NULL OR approval_id > 0)
        AND (approver IS NULL OR (approver <> '' AND approver <> author AND approval_id IS NOT NULL))
        AND (status NOT IN ('approved','rejected','published','disabled') OR approver IS NOT NULL)
    ),
    CONSTRAINT chk_membership_release_state CHECK (
        (status IN ('draft','in_review','approved','rejected') AND published_at IS NULL AND disabled_at IS NULL)
        OR (status = 'published' AND published_at IS NOT NULL AND disabled_at IS NULL)
        OR (status = 'disabled' AND published_at IS NOT NULL AND disabled_at IS NOT NULL AND disabled_at >= published_at)
    )
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='配置版本发布记录，保留历史有效时间及 IAM 审批引用';

CREATE TABLE membership_benefit_configs (
    benefit_code VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '稳定权益编码，配置版本变化不重置业务幂等范围',
    version BIGINT UNSIGNED NOT NULL COMMENT '权益发布包版本，实例和决策冻结此版本',
    config_type VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT 'benefit' COMMENT '发布包领域，固定为 benefit',
    benefit_type VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '资格 eligibility、折扣 discount、配额 quota 或发券 coupon_grant',
    owner_service VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '提供权威资格、定价、库存或发券的业务方编码',
    scope_type VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '业务资源范围：platform、category、product、sku、shop 或 content',
    scope_ids JSON NOT NULL COMMENT '范围内的权威资源 ID 数组，平台范围用空数组，其他范围空数组表示未选择资源',
    limit_count INT UNSIGNED DEFAULT NULL COMMENT '每周期基础数量上限，单位份，空值表示没有配置基础上限',
    period_type VARCHAR(12) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '周期类型：none、month、year 或 lifetime；自然周期使用 Asia/Shanghai',
    stack_policy VARCHAR(12) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '同码权益决策策略：PRIORITY、MAX 或 EXCLUSIVE',
    funding_policy JSON NOT NULL COMMENT '平台与商家承担策略的白名单对象，涉及商家须有权威合同',
    policy_json JSON NOT NULL COMMENT '由权益类型白名单解析的参数对象；等级、档位和标签资格见绑定表',
    status VARCHAR(8) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT 'disabled' COMMENT 'enabled 启用或 disabled 停用，仍须命中已发布的有效版本',
    effective_at DATETIME(3) NOT NULL COMMENT '此权益版本有效起点，UTC 毫秒，含该时刻',
    end_at DATETIME(3) DEFAULT NULL COMMENT '此权益版本有效终点，UTC 毫秒，不含该时刻，空值表示未指定终点',
    PRIMARY KEY (benefit_code,version),
    KEY idx_membership_benefit_effective (benefit_code,effective_at,version),
    KEY idx_membership_benefit_release (config_type,version),
    CONSTRAINT fk_membership_benefit_release FOREIGN KEY (config_type,version) REFERENCES membership_config_releases (config_type,version),
    CONSTRAINT chk_membership_benefit_config CHECK (
        benefit_code <> '' AND owner_service <> '' AND version > 0 AND config_type = 'benefit'
        AND benefit_type IN ('eligibility','discount','quota','coupon_grant') AND status IN ('enabled','disabled')
        AND scope_type IN ('platform','category','product','sku','shop','content') AND JSON_TYPE(scope_ids) = 'ARRAY'
        AND (scope_type <> 'platform' OR JSON_LENGTH(scope_ids) = 0)
        AND period_type IN ('none','month','year','lifetime') AND stack_policy IN ('PRIORITY','MAX','EXCLUSIVE')
        AND JSON_TYPE(funding_policy) = 'OBJECT' AND JSON_TYPE(policy_json) = 'OBJECT'
        AND (end_at IS NULL OR effective_at < end_at)
    )
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='按事件有效时间选择的版本化会员权益定义';

CREATE TABLE membership_benefit_bindings (
    config_version BIGINT UNSIGNED NOT NULL COMMENT '目标权益发布包版本，与权益定义版本一致',
    benefit_code VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '所绑定的稳定权益编码',
    target_type VARCHAR(8) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '绑定对象类型：等级 level、付费档位 tier 或经验证的业务标签 tag',
    target_code VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '目标编码，等级为 lv0 至 lv6，档位为 normal、vip 或 svip',
    priority SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '同码按优先级选择时的顺序，数值大者优先，SVIP 优先于 VIP',
    policy_json JSON NOT NULL COMMENT '白名单参数覆盖对象，如折扣基点、数量或展示编码',
    PRIMARY KEY (config_version,benefit_code,target_type,target_code),
    KEY idx_membership_benefit_binding_config (benefit_code,config_version),
    CONSTRAINT fk_membership_benefit_binding_config FOREIGN KEY (benefit_code,config_version) REFERENCES membership_benefit_configs (benefit_code,version),
    CONSTRAINT chk_membership_benefit_binding CHECK (
        config_version > 0 AND JSON_TYPE(policy_json) = 'OBJECT'
        AND ((target_type = 'tier' AND target_code IN ('normal','vip','svip'))
            OR (target_type = 'level' AND target_code IN ('lv0','lv1','lv2','lv3','lv4','lv5','lv6'))
            OR (target_type = 'tag' AND target_code <> ''))
    )
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='版本内的权益资格绑定及策略覆盖，业务身份与 IAM 授权独立';

-- 周期行锁定后再计划发放实例，同一事务结合已发总数和待发实例计算补差。
-- 实际核销或撤销不减少已发总数，续费、升档和配置切换共享此永久业务键。
CREATE TABLE membership_benefit_period_grants (
    user_id VARCHAR(255) NOT NULL COMMENT '权益所属 users.user_id，长度和排序规则与权威用户表一致',
    benefit_code VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '稳定权益编码，跨版本使用同一已发额度',
    period_key VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '按 Asia/Shanghai 生成的规范化周期键，含周期类型，不含档位或规则版本',
    total_granted BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '该周期累计确认发放的份数，使用或撤销均不扣回',
    version BIGINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '每次更新单调递增的周期记录版本',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '周期行建立时间，UTC 毫秒',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '最近周期更新的时间，UTC 毫秒',
    PRIMARY KEY (user_id,benefit_code,period_key),
    CONSTRAINT chk_membership_benefit_period CHECK (user_id <> '' AND benefit_code <> '' AND period_key <> '' AND version > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='按用户、权益和周期保留的发放总数与幂等锚点';

-- 保持周期幂等锚点和已发总量单调，旧请求重放不能通过改写周期状态重新领取。
CREATE TRIGGER hg_membership_benefit_period_update BEFORE UPDATE ON membership_benefit_period_grants FOR EACH ROW
BEGIN
    IF BINARY NEW.user_id <> BINARY OLD.user_id OR NEW.benefit_code <> OLD.benefit_code OR NEW.period_key <> OLD.period_key
        OR NEW.total_granted < OLD.total_granted OR NEW.version <= OLD.version THEN
        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = '权益发放周期不可更换，累计发放量不能回退且版本必须递增';
    END IF;
END;

CREATE TABLE membership_user_benefits (
    user_id VARCHAR(255) NOT NULL COMMENT '权益所属 users.user_id，按该用户路由至同一分片',
    benefit_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '权益实例稳定业务 ID',
    benefit_code VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '实例对应的稳定权益编码',
    config_version BIGINT UNSIGNED NOT NULL COMMENT '发放决策冻结的权益配置版本',
    period_key VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL COMMENT '对应的发放周期键，非周期实例为空',
    occurrence_key VARCHAR(128) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '发放或补差业务幂等键，同一发放重试须保持不变',
    total_count INT UNSIGNED NOT NULL COMMENT '实例权益总份数，必须为正；已发实例可用数为总份数减去预占、核销和未使用撤销份数',
    reserved_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '暂时预占的份数，未计入已核销',
    used_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '已确认核销且尚未按策略返还的份数',
    revoked_unused INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '已撤销的未使用份数',
    starts_at DATETIME(3) NOT NULL COMMENT '实例生效起点，UTC 毫秒，含该时刻',
    expires_at DATETIME(3) NOT NULL COMMENT '实例到期终点，UTC 毫秒，不含该时刻',
    owner_ref VARCHAR(128) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL COMMENT '权威业务方的发券或发放对象 ID，未取得时为空',
    state VARCHAR(8) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT 'pending' COMMENT '待发 pending、已确认发放 issued、失败 failed 或已撤销 revoked',
    issued_at DATETIME(3) DEFAULT NULL COMMENT '权威确认发放时刻，UTC 毫秒，未发放为空',
    next_retry_at DATETIME(3) DEFAULT NULL COMMENT '下次允许发放尝试的时间，UTC 毫秒，无待重试任务时为空',
    version BIGINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '实例状态和配额的并发控制版本，每次变动递增',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '发放实例记录时间，UTC 毫秒',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '最近实例更新的时间，UTC 毫秒',
    PRIMARY KEY (user_id,benefit_id),
    UNIQUE KEY uk_membership_benefit_occurrence (user_id,occurrence_key),
    KEY idx_membership_benefit_active (user_id,state,expires_at,benefit_id),
    KEY idx_membership_benefit_period_instances (user_id,benefit_code,period_key,state,benefit_id),
    KEY idx_membership_benefit_retry (state,next_retry_at,user_id,benefit_id),
    KEY idx_membership_benefit_instance_config (benefit_code,config_version),
    CONSTRAINT fk_membership_benefit_instance_config FOREIGN KEY (benefit_code,config_version) REFERENCES membership_benefit_configs (benefit_code,version),
    CONSTRAINT fk_membership_benefit_period FOREIGN KEY (user_id,benefit_code,period_key) REFERENCES membership_benefit_period_grants (user_id,benefit_code,period_key),
    CONSTRAINT chk_membership_benefit_instance CHECK (
        user_id <> '' AND benefit_id <> '' AND benefit_code <> '' AND occurrence_key <> '' AND config_version > 0 AND version > 0
        AND starts_at < expires_at AND total_count > 0 AND reserved_count + used_count + revoked_unused <= total_count
        AND (owner_ref IS NULL OR owner_ref <> '')
        AND ((state IN ('pending','failed') AND issued_at IS NULL AND reserved_count = 0 AND used_count = 0)
            OR (state = 'issued' AND issued_at IS NOT NULL AND next_retry_at IS NULL)
            OR (state = 'revoked' AND reserved_count = 0 AND used_count + revoked_unused = total_count AND next_retry_at IS NULL))
    )
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='会员权益发放实例及份数约束，发放键随业务事实长期保留';

-- 预占与后续动作在同一用户分片内校验状态和版本，更新实例、核销记录与追加流水。
CREATE TABLE membership_benefit_usages (
    user_id VARCHAR(255) NOT NULL COMMENT '权益使用者的权威 users.user_id，也是权益实例所属用户',
    usage_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '权益预占及后续核销的稳定业务 ID',
    benefit_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '本次预占绑定的同用户权益实例 ID',
    business_key VARCHAR(128) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '服务端按业务方、订单与权益归一化的预占请求键，重放时不变化',
    request_hash BINARY(32) NOT NULL COMMENT '规范化预占请求的 SHA-256 摘要，32 字节，用于拒绝同键异载荷',
    state VARCHAR(12) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT 'reserved' COMMENT '预占 reserved、确认 confirmed、释放 released、按原策略返还 refunded',
    quantity INT UNSIGNED NOT NULL COMMENT '本次预占的权益份数，必须为正',
    decision_snapshot JSON NOT NULL COMMENT '预占冻结的权威决策对象，包含版本、范围、规则和交易授权证据',
    expires_at DATETIME(3) NOT NULL COMMENT '预占到期时刻，UTC 毫秒，释放前须核验订单权威状态',
    version BIGINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '核销状态并发控制版本，互斥状态变更时递增',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '预占创建时间，UTC 毫秒',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '最近状态变更时间，UTC 毫秒',
    PRIMARY KEY (user_id,usage_id),
    UNIQUE KEY uk_membership_benefit_business (user_id,business_key),
    KEY idx_membership_benefit_usage_expiry (state,expires_at,user_id,usage_id),
    KEY idx_membership_benefit_usage_instance (user_id,benefit_id,usage_id),
    CONSTRAINT fk_membership_benefit_usage_instance FOREIGN KEY (user_id,benefit_id) REFERENCES membership_user_benefits (user_id,benefit_id),
    CONSTRAINT chk_membership_benefit_usage CHECK (
        user_id <> '' AND usage_id <> '' AND business_key <> '' AND quantity > 0 AND version > 0 AND created_at < expires_at
        AND state IN ('reserved','confirmed','released','refunded') AND JSON_TYPE(decision_snapshot) = 'OBJECT'
    )
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='权益预占和核销状态，永久保留可重放的业务唯一键';

-- 决策和请求身份随预占冻结。确认与释放互斥，退款只能从已确认状态进入。
CREATE TRIGGER hg_membership_benefit_usage_update BEFORE UPDATE ON membership_benefit_usages FOR EACH ROW
BEGIN
    IF BINARY NEW.user_id <> BINARY OLD.user_id OR NEW.usage_id <> OLD.usage_id OR NEW.benefit_id <> OLD.benefit_id
        OR NEW.business_key <> OLD.business_key OR NEW.request_hash <> OLD.request_hash OR NEW.quantity <> OLD.quantity
        OR NEW.decision_snapshot <> OLD.decision_snapshot OR NEW.expires_at <> OLD.expires_at OR NEW.created_at <> OLD.created_at
        OR NEW.version <> OLD.version + 1
        OR NOT ((OLD.state = 'reserved' AND NEW.state IN ('confirmed','released')) OR (OLD.state = 'confirmed' AND NEW.state = 'refunded')) THEN
        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = '权益核销状态变更冲突或预占快照已被改写';
    END IF;
END;

CREATE TABLE membership_benefit_usage_ledgers (
    user_id VARCHAR(255) NOT NULL COMMENT '核销流水对应的权威 users.user_id',
    usage_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '流转动作对应的同用户预占 ID',
    operation_key VARCHAR(128) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '预占状态流转的稳定操作幂等键，限当前预占',
    usage_version BIGINT UNSIGNED NOT NULL COMMENT '操作完成后的核销版本，每个版本最多一条流水',
    action VARCHAR(12) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '预占 reserve、确认 confirm、释放 release 或返还 refund',
    quantity INT UNSIGNED NOT NULL COMMENT '本次操作涉及的权益份数，必须为正，方向由动作决定',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '操作提交入库时间，UTC 毫秒，归档范围使用此时间',
    PRIMARY KEY (user_id,usage_id,operation_key),
    UNIQUE KEY uk_membership_benefit_usage_version (user_id,usage_id,usage_version),
    KEY idx_membership_benefit_usage_archive (created_at,user_id,usage_id,operation_key),
    CONSTRAINT fk_membership_benefit_ledger_usage FOREIGN KEY (user_id,usage_id) REFERENCES membership_benefit_usages (user_id,usage_id),
    CONSTRAINT chk_membership_benefit_usage_ledger CHECK (operation_key <> '' AND usage_version > 0 AND quantity > 0 AND action IN ('reserve','confirm','release','refund'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='追加式权益使用流水，归档须保留操作重放查询能力';

CREATE TABLE membership_exception_cases (
    case_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '会员异常工单的稳定业务 ID',
    user_id VARCHAR(255) DEFAULT NULL COMMENT '异常涉及的权威 users.user_id，平台级异常为空',
    case_type VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '异常类型的稳定编码，限定来源幂等范围',
    source_key VARCHAR(128) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '权威业务来源键，同类异常重放须返回原工单',
    state VARCHAR(20) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT 'open' COMMENT '待处理 open、待审批 awaiting_approval、待重试 retrying、已解决 resolved 或已关闭 closed',
    attempt INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '已执行的补偿尝试次数，由重试策略设置上限',
    next_attempt_at DATETIME(3) DEFAULT NULL COMMENT '下次允许补偿重试的时间，UTC 毫秒，无待重试任务时为空',
    reason VARCHAR(255) NOT NULL COMMENT '脱敏原因或失败摘要，禁止保存敏感载荷',
    scope_type VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT 'global' COMMENT '服务端授权的 IAM 作用域类型，平台级使用 global',
    scope_id VARCHAR(64) NOT NULL DEFAULT '' COMMENT 'IAM 作用域 ID，global 使用空串',
    requester_id VARCHAR(255) DEFAULT NULL COMMENT '发起人工操作的权威用户 ID，自动检测且无人工申请时为空',
    approver_id VARCHAR(255) DEFAULT NULL COMMENT '审批人的权威用户 ID，未裁决为空，不得与申请人相同',
    approval_id BIGINT UNSIGNED DEFAULT NULL COMMENT '已有 IAM 审批记录 ID，无申请时为空',
    version BIGINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '工单状态的并发控制版本，每次状态变更递增',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '首次异常检测入库时间，UTC 毫秒',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '最近工单状态更新时间，UTC 毫秒',
    resolved_at DATETIME(3) DEFAULT NULL COMMENT '完成处理或关闭的时间，UTC 毫秒，未结束为空',
    PRIMARY KEY (case_id),
    UNIQUE KEY uk_membership_case_source (case_type,source_key),
    KEY idx_membership_case_retry (state,next_attempt_at,case_id),
    KEY idx_membership_case_user (user_id,created_at,case_id),
    CONSTRAINT chk_membership_case_identity CHECK (case_id <> '' AND case_type <> '' AND source_key <> '' AND reason <> '' AND version > 0),
    CONSTRAINT chk_membership_case_scope CHECK (scope_type <> '' AND ((scope_type = 'global') = (scope_id = ''))),
    CONSTRAINT chk_membership_case_approval CHECK (
        (approval_id IS NULL OR approval_id > 0)
        AND (approver_id IS NULL OR (approver_id <> '' AND requester_id IS NOT NULL AND requester_id <> ''
            AND approver_id <> requester_id AND approval_id IS NOT NULL))
    ),
    CONSTRAINT chk_membership_case_state CHECK (
        (state IN ('open','awaiting_approval','retrying') AND resolved_at IS NULL)
        OR (state IN ('resolved','closed') AND resolved_at IS NOT NULL AND next_attempt_at IS NULL)
    )
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='会员异常补偿工单及权限、审批证据';

CREATE TABLE membership_admin_audits (
    audit_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '会员运营审计记录的稳定业务 ID',
    actor_id VARCHAR(255) NOT NULL COMMENT '操作人的权威 users.user_id',
    approver_id VARCHAR(255) DEFAULT NULL COMMENT '已记录的审批人权威用户 ID，无审批时为空',
    scope_type VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '执行时服务端校验的 IAM 作用域类型',
    scope_id VARCHAR(64) NOT NULL DEFAULT '' COMMENT '执行时服务端校验的 IAM 作用域 ID，global 使用空串',
    permission_code VARCHAR(128) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '本次动作对应的已有 IAM 权限编码',
    action VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '会员运营动作的稳定编码',
    target_type VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '操作对象的领域类型编码',
    target_id VARCHAR(255) NOT NULL COMMENT '实际操作对象的权威业务 ID',
    request_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '服务端请求关联 ID，同一请求可能产生多条审计',
    trace_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL COMMENT '调用链追踪 ID，未分配时为空',
    reason VARCHAR(255) NOT NULL DEFAULT '' COMMENT '脱敏操作或失败原因，无原因时为空串',
    before_snapshot JSON DEFAULT NULL COMMENT '脱敏变更前快照，无适用数据时为空',
    after_snapshot JSON DEFAULT NULL COMMENT '脱敏变更后快照，无适用数据时为空',
    approval_id BIGINT UNSIGNED DEFAULT NULL COMMENT '已有 IAM 审批记录 ID，无审批时为空',
    mfa_verified_at DATETIME(3) DEFAULT NULL COMMENT '该动作所用 MFA 核验时间，UTC 毫秒，无核验时为空',
    result VARCHAR(12) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '操作结果：成功 succeeded、拒绝 denied 或失败 failed',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '不可变审计记录时间，UTC 毫秒',
    PRIMARY KEY (audit_id),
    KEY idx_membership_audit_target (target_type,target_id,created_at,audit_id),
    KEY idx_membership_audit_actor (actor_id,created_at,audit_id),
    KEY idx_membership_audit_request (request_id,audit_id),
    CONSTRAINT chk_membership_admin_audit CHECK (
        audit_id <> '' AND actor_id <> '' AND permission_code <> '' AND action <> '' AND target_type <> '' AND target_id <> '' AND request_id <> ''
        AND scope_type <> '' AND ((scope_type = 'global') = (scope_id = ''))
        AND (approval_id IS NULL OR approval_id > 0) AND (approver_id IS NULL OR (approver_id <> '' AND approval_id IS NOT NULL))
        AND result IN ('succeeded','denied','failed')
    )
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='追加式会员运营审计，授权变更本身仍由 IAM 记录';

CREATE TABLE membership_archive_manifests (
    manifest_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '归档批次的稳定业务 ID',
    range_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '固定数据范围的确定性业务 ID，重试沿用原 ID',
    shard_id SMALLINT UNSIGNED NOT NULL COMMENT '归档范围所属会员逻辑分片编号',
    dataset VARCHAR(48) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '归档数据集稳定编码，例如 benefit_usage_ledgers',
    seq_from BIGINT UNSIGNED DEFAULT NULL COMMENT '归档序列下界，含该序号，无序号范围时为空',
    seq_to BIGINT UNSIGNED DEFAULT NULL COMMENT '归档序列上界，不含该序号，无序号范围时为空',
    time_from DATETIME(3) DEFAULT NULL COMMENT '归档时间下界，UTC 毫秒，含该时刻，无时间范围时为空',
    time_to DATETIME(3) DEFAULT NULL COMMENT '归档时间上界，UTC 毫秒，不含该时刻，无时间范围时为空',
    row_count BIGINT UNSIGNED DEFAULT NULL COMMENT '已导出记录行数，生成前为空，空归档可为0',
    sums JSON DEFAULT NULL COMMENT '用于双向对账的汇总对象，含口径及整数汇总，无结果时为空',
    checksum BINARY(32) DEFAULT NULL COMMENT '已校验对象的 SHA-256 摘要，32 字节，生成前为空',
    object_key VARBINARY(1024) DEFAULT NULL COMMENT '私有对象键的原始字节，未上传时为空',
    schema_version BIGINT UNSIGNED NOT NULL COMMENT '归档记录格式版本，从1开始',
    state VARCHAR(12) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT 'pending' COMMENT '待导出 pending、已上传 uploaded、已验证 verified、已提交 committed 或失败 failed',
    verified_at DATETIME(3) DEFAULT NULL COMMENT '对象、范围、行数和汇总核验通过时间，UTC 毫秒，未验证为空',
    committed_at DATETIME(3) DEFAULT NULL COMMENT '归档清单确认提交时间，UTC 毫秒，未提交为空',
    retain_until DATETIME(3) DEFAULT NULL COMMENT '归档对应热数据的最低保留截止时间，UTC 毫秒，尚未指定时为空',
    purge_approval_id BIGINT UNSIGNED DEFAULT NULL COMMENT '清理热数据所用已有 IAM 审批记录 ID，未批准时为空',
    hot_purged_at DATETIME(3) DEFAULT NULL COMMENT '热库重复数据分批清理完成时间，UTC 毫秒，未清理为空',
    version BIGINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '清单状态的并发控制版本，每次更新递增',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '归档范围冻结时间，UTC 毫秒',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '最近状态更新时间，UTC 毫秒',
    PRIMARY KEY (manifest_id),
    UNIQUE KEY uk_membership_archive_range (shard_id,dataset,range_id),
    KEY idx_membership_archive_time (shard_id,dataset,state,time_from,manifest_id),
    CONSTRAINT chk_membership_archive_range CHECK (
        manifest_id <> '' AND range_id <> '' AND dataset <> '' AND schema_version > 0 AND version > 0
        AND (seq_from IS NOT NULL OR time_from IS NOT NULL)
        AND ((seq_from IS NULL AND seq_to IS NULL) OR (seq_from IS NOT NULL AND seq_to IS NOT NULL AND seq_from < seq_to))
        AND ((time_from IS NULL AND time_to IS NULL) OR (time_from IS NOT NULL AND time_to IS NOT NULL AND time_from < time_to))
    ),
    CONSTRAINT chk_membership_archive_state CHECK (
        state IN ('pending','uploaded','verified','committed','failed')
        AND (state NOT IN ('uploaded','verified','committed') OR (
            row_count IS NOT NULL AND sums IS NOT NULL AND JSON_TYPE(sums) = 'OBJECT'
            AND checksum IS NOT NULL AND object_key IS NOT NULL AND OCTET_LENGTH(object_key) > 0
        ))
        AND ((state IN ('verified','committed')) = (verified_at IS NOT NULL))
        AND ((state = 'committed' AND committed_at IS NOT NULL AND committed_at >= verified_at)
            OR (state <> 'committed' AND committed_at IS NULL))
        AND (purge_approval_id IS NULL OR purge_approval_id > 0)
        AND (hot_purged_at IS NULL OR (state = 'committed' AND purge_approval_id IS NOT NULL AND hot_purged_at >= committed_at
            AND (retain_until IS NULL OR hot_purged_at >= retain_until)))
    )
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='归档清单及核验证据，永久业务幂等键不得随热流水清理';

-- 旧写入仍用成长 worker 默认名和原主键。历史行及旧写入没有可信载荷摘要和 Kafka 坐标，不回填推测值。
-- 旧处理时间取 created_at。等旧查询完成切换再调整唯一性，当前不同消费者不得复用同一用户事件 ID。
ALTER TABLE membership_event_inbox
    ADD COLUMN consumer_name VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT 'membership_growth' COMMENT '稳定消费入口名称，兼容原 membership_growth 工作者',
    ADD COLUMN payload_hash BINARY(32) DEFAULT NULL COMMENT '规范化载荷的 SHA-256 摘要，32 字节；旧入口未记录时为空',
    ADD COLUMN status VARCHAR(12) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT 'processed' COMMENT '待处理 pending、已处理 processed 或失败 failed；旧写入在处理事务内完成',
    ADD COLUMN processed_at DATETIME(3) DEFAULT NULL COMMENT '处理完成时间，UTC 毫秒，旧已处理行为空时读 created_at',
    ADD COLUMN topic VARCHAR(128) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL COMMENT 'Kafka 原始主题，非 Kafka 或旧入口未记录时为空',
    ADD COLUMN partition_id INT UNSIGNED DEFAULT NULL COMMENT 'Kafka 原始分区编号，非 Kafka 或旧入口未记录时为空',
    ADD COLUMN offset_id BIGINT UNSIGNED DEFAULT NULL COMMENT 'Kafka 原始分区位点，非 Kafka 或旧入口未记录时为空',
    ALGORITHM=INSTANT;

-- 旧行和旧写入默认归属 membership_growth。同一事件由各消费入口独立处理。
-- 更换聚簇主键需在线重建，先部署按消费者过滤的读取，再启用其他消费者。
ALTER TABLE membership_event_inbox
    DROP PRIMARY KEY,
    ADD PRIMARY KEY (user_id,consumer_name,event_id),
    ADD KEY idx_membership_inbox_processed (processed_at,user_id,consumer_name,event_id),
    ALGORITHM=INPLACE, LOCK=NONE;

-- 在热表上追加 CHECK 需要复制整表。旧行由兼容默认值满足约束，新写入逐行校验处理结果与完整坐标。
CREATE TRIGGER hg_membership_inbox_insert BEFORE INSERT ON membership_event_inbox FOR EACH ROW
BEGIN
    IF NEW.consumer_name = '' OR NEW.status NOT IN ('pending','processed','failed')
        OR (NEW.payload_hash IS NULL AND (NEW.consumer_name <> 'membership_growth' OR NEW.status <> 'processed'))
        OR (NEW.status = 'processed' AND NEW.payload_hash IS NOT NULL AND NEW.processed_at IS NULL)
        OR (NEW.status <> 'processed' AND NEW.processed_at IS NOT NULL)
        OR NEW.topic = '' OR (NEW.topic IS NULL) <> (NEW.partition_id IS NULL) OR (NEW.topic IS NULL) <> (NEW.offset_id IS NULL) THEN
        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = '会员收件箱处理状态、载荷摘要或 Kafka 坐标无效';
    END IF;
END;

CREATE TRIGGER hg_membership_inbox_update BEFORE UPDATE ON membership_event_inbox FOR EACH ROW
BEGIN
    IF NEW.consumer_name = '' OR NEW.status NOT IN ('pending','processed','failed')
        OR (NEW.payload_hash IS NULL AND (NEW.consumer_name <> 'membership_growth' OR NEW.status <> 'processed'))
        OR (NEW.status = 'processed' AND NEW.payload_hash IS NOT NULL AND NEW.processed_at IS NULL)
        OR (NEW.status <> 'processed' AND NEW.processed_at IS NOT NULL)
        OR NEW.topic = '' OR (NEW.topic IS NULL) <> (NEW.partition_id IS NULL) OR (NEW.topic IS NULL) <> (NEW.offset_id IS NULL) THEN
        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = '会员收件箱处理状态、载荷摘要或 Kafka 坐标无效';
    END IF;
END;

-- 配置子表写入持有草稿发布行的共享锁，与提审或发布串行。发布后只能记录停用时间，历史内容仍可按事件时间查阅。
CREATE TRIGGER hg_membership_release_update BEFORE UPDATE ON membership_config_releases FOR EACH ROW
BEGIN
    IF NEW.release_id <> OLD.release_id OR NEW.config_type <> OLD.config_type OR NEW.version <> OLD.version
        OR OLD.status = 'disabled'
        OR (OLD.status = 'published' AND (
            NEW.status <> 'disabled' OR NEW.revision <> OLD.revision + 1 OR NEW.effective_at <> OLD.effective_at
            OR BINARY NEW.author <> BINARY OLD.author OR NOT (BINARY NEW.approver <=> BINARY OLD.approver)
            OR NOT (NEW.approval_id <=> OLD.approval_id) OR NEW.scope_type <> OLD.scope_type
            OR BINARY NEW.scope_id <> BINARY OLD.scope_id OR NEW.checksum <> OLD.checksum
            OR NOT (NEW.published_at <=> OLD.published_at) OR NEW.created_at <> OLD.created_at
        )) THEN
        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = '会员配置发布版本及已发布内容不可覆盖';
    END IF;
END;

CREATE TRIGGER hg_membership_release_delete BEFORE DELETE ON membership_config_releases FOR EACH ROW
BEGIN
    IF OLD.status IN ('published','disabled') THEN
        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = '已发布会员配置版本须保留';
    END IF;
END;

CREATE TRIGGER hg_membership_benefit_config_insert BEFORE INSERT ON membership_benefit_configs FOR EACH ROW
BEGIN
    DECLARE hg_status VARCHAR(16);
    SELECT status INTO hg_status FROM membership_config_releases WHERE config_type = 'benefit' AND version = NEW.version FOR SHARE;
    IF hg_status IS NULL OR hg_status <> 'draft' THEN
        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = '权益配置只能写入草稿版本';
    END IF;
END;

CREATE TRIGGER hg_membership_benefit_config_update BEFORE UPDATE ON membership_benefit_configs FOR EACH ROW
BEGIN
    DECLARE hg_status VARCHAR(16);
    SELECT status INTO hg_status FROM membership_config_releases WHERE config_type = 'benefit' AND version = OLD.version FOR SHARE;
    IF hg_status <> 'draft' OR NEW.version <> OLD.version OR NEW.benefit_code <> OLD.benefit_code THEN
        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = '权益配置只能修改草稿内容';
    END IF;
END;

CREATE TRIGGER hg_membership_benefit_config_delete BEFORE DELETE ON membership_benefit_configs FOR EACH ROW
BEGIN
    DECLARE hg_status VARCHAR(16);
    SELECT status INTO hg_status FROM membership_config_releases WHERE config_type = 'benefit' AND version = OLD.version FOR SHARE;
    IF hg_status <> 'draft' THEN
        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = '提交审核后的权益配置不能删除';
    END IF;
END;

CREATE TRIGGER hg_membership_benefit_binding_insert BEFORE INSERT ON membership_benefit_bindings FOR EACH ROW
BEGIN
    DECLARE hg_status VARCHAR(16);
    SELECT status INTO hg_status FROM membership_config_releases WHERE config_type = 'benefit' AND version = NEW.config_version FOR SHARE;
    IF hg_status IS NULL OR hg_status <> 'draft' THEN
        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = '权益绑定只能写入草稿版本';
    END IF;
END;

CREATE TRIGGER hg_membership_benefit_binding_update BEFORE UPDATE ON membership_benefit_bindings FOR EACH ROW
BEGIN
    DECLARE hg_status VARCHAR(16);
    SELECT status INTO hg_status FROM membership_config_releases WHERE config_type = 'benefit' AND version = OLD.config_version FOR SHARE;
    IF hg_status <> 'draft' OR NEW.config_version <> OLD.config_version THEN
        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = '权益绑定只能修改草稿内容';
    END IF;
END;

CREATE TRIGGER hg_membership_benefit_binding_delete BEFORE DELETE ON membership_benefit_bindings FOR EACH ROW
BEGIN
    DECLARE hg_status VARCHAR(16);
    SELECT status INTO hg_status FROM membership_config_releases WHERE config_type = 'benefit' AND version = OLD.config_version FOR SHARE;
    IF hg_status <> 'draft' THEN
        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = '提交审核后的权益绑定不能删除';
    END IF;
END;

-- 仅种植 §5 的配置示例，发布包为草稿，定义均停用。未选择参与商品、内容或券模板，不写发放、权限和交易数据。
START TRANSACTION;
SET @hg_membership_benefit_configs_v1 = CAST('[
    ["identity_badge","eligibility","query","platform",null,"none","PRIORITY",{"mode":"none"},{}],
    ["commerce_member_discount","discount","pricing","product",null,"none","PRIORITY",{"mode":"contract_required"},{}],
    ["monthly_coupon","coupon_grant","coupon","platform",null,"month","PRIORITY",{"mode":"owner_required"},{"claimable":false}],
    ["monthly_shipping_coupon","coupon_grant","coupon","platform",null,"month","PRIORITY",{"mode":"owner_required"},{"claimable":false}],
    ["commerce_member_activity","eligibility","commerce","platform",null,"none","PRIORITY",{"mode":"none"},{}],
    ["video_quality_4k","eligibility","video","content",null,"none","PRIORITY",{"mode":"none"},{"source_required":true}],
    ["video_member_content","eligibility","video","content",null,"none","PRIORITY",{"mode":"none"},{}],
    ["im_member_theme","eligibility","im","platform",null,"none","PRIORITY",{"mode":"none"},{}],
    ["customer_service_priority","eligibility","customer-service","platform",null,"none","PRIORITY",{"mode":"none"},{}],
    ["birthday_gift","quota","campaign","platform",1,"year","PRIORITY",{"mode":"owner_required"},{"claimable":false}]
]' AS JSON);
SET @hg_membership_benefit_bindings_v1 = CAST('[
    ["identity_badge","tier","normal",0,{"eligible":false}],
    ["identity_badge","tier","vip",10,{"badge_code":"vip"}],
    ["identity_badge","tier","svip",20,{"badge_code":"svip"}],
    ["identity_badge","level","lv1",1,{"badge_code":"lv1","title_key":"membership.level.lv1"}],
    ["identity_badge","level","lv2",2,{"badge_code":"lv2","title_key":"membership.level.lv2"}],
    ["identity_badge","level","lv3",3,{"badge_code":"lv3","title_key":"membership.level.lv3"}],
    ["identity_badge","level","lv4",4,{"badge_code":"lv4","title_key":"membership.level.lv4"}],
    ["identity_badge","level","lv5",5,{"badge_code":"lv5","title_key":"membership.level.lv5"}],
    ["identity_badge","level","lv6",6,{"badge_code":"lv6","title_key":"membership.level.lv6"}],
    ["commerce_member_discount","tier","normal",0,{"discount_bps":10000}],
    ["commerce_member_discount","tier","vip",10,{"discount_bps":9800}],
    ["commerce_member_discount","tier","svip",20,{"discount_bps":9500}],
    ["monthly_coupon","tier","normal",0,{"quantity":0}],
    ["monthly_coupon","tier","vip",10,{"quantity":2}],
    ["monthly_coupon","tier","svip",20,{"quantity":5}],
    ["monthly_shipping_coupon","tier","normal",0,{"quantity":0}],
    ["monthly_shipping_coupon","tier","vip",10,{"quantity":2}],
    ["monthly_shipping_coupon","tier","svip",20,{"quantity":5}],
    ["commerce_member_activity","tier","normal",0,{"eligible":false}],
    ["commerce_member_activity","tier","vip",10,{"eligible":true}],
    ["commerce_member_activity","tier","svip",20,{"eligible":true}],
    ["video_quality_4k","tier","normal",0,{"eligible":false}],
    ["video_quality_4k","tier","vip",10,{"eligible":true}],
    ["video_quality_4k","tier","svip",20,{"eligible":true}],
    ["video_member_content","tier","normal",0,{"eligible":false}],
    ["video_member_content","tier","vip",10,{"eligible":true}],
    ["video_member_content","tier","svip",20,{"eligible":true}],
    ["im_member_theme","tier","normal",0,{"eligible":false}],
    ["im_member_theme","tier","vip",10,{"eligible":true}],
    ["im_member_theme","tier","svip",20,{"eligible":true}],
    ["customer_service_priority","tier","normal",0,{"queue":"normal"}],
    ["customer_service_priority","tier","vip",10,{"queue":"exclusive"}],
    ["customer_service_priority","tier","svip",20,{"queue":"priority"}],
    ["birthday_gift","tier","normal",0,{"package_code":"basic","quantity":1}],
    ["birthday_gift","tier","vip",10,{"package_code":"vip","quantity":1}],
    ["birthday_gift","tier","svip",20,{"package_code":"svip","quantity":1}]
]' AS JSON);

-- 发布包、定义和绑定一次提交。重复执行 seed 时，已有版本的内容及状态都按原记录保留。
INSERT INTO membership_config_releases (release_id,config_type,version,effective_at,author,checksum)
SELECT 'membership-benefits-v1','benefit',1,'1970-01-01 00:00:00.000','migration-000139',
       UNHEX(SHA2(CONCAT('benefit:1:1970-01-01 00:00:00.000:disabled:[]:',
                        @hg_membership_benefit_configs_v1,':',@hg_membership_benefit_bindings_v1),256))
WHERE NOT EXISTS (SELECT 1 FROM membership_config_releases WHERE config_type = 'benefit' AND version = 1);
SET @hg_membership_benefit_v1_created = ROW_COUNT();

INSERT INTO membership_benefit_configs
    (benefit_code,version,benefit_type,owner_service,scope_type,scope_ids,limit_count,period_type,stack_policy,funding_policy,policy_json,effective_at)
SELECT hg_seed.benefit_code,1,hg_seed.benefit_type,hg_seed.owner_service,hg_seed.scope_type,JSON_ARRAY(),
       hg_seed.limit_count,hg_seed.period_type,hg_seed.stack_policy,hg_seed.funding_policy,hg_seed.policy_json,'1970-01-01 00:00:00.000'
FROM JSON_TABLE(@hg_membership_benefit_configs_v1, '$[*]' COLUMNS (
    benefit_code VARCHAR(64) PATH '$[0]',
    benefit_type VARCHAR(16) PATH '$[1]',
    owner_service VARCHAR(64) PATH '$[2]',
    scope_type VARCHAR(16) PATH '$[3]',
    limit_count INT UNSIGNED PATH '$[4]',
    period_type VARCHAR(12) PATH '$[5]',
    stack_policy VARCHAR(12) PATH '$[6]',
    funding_policy JSON PATH '$[7]',
    policy_json JSON PATH '$[8]'
)) AS hg_seed
WHERE @hg_membership_benefit_v1_created = 1;

INSERT INTO membership_benefit_bindings (config_version,benefit_code,target_type,target_code,priority,policy_json)
SELECT 1,hg_seed.benefit_code,hg_seed.target_type,hg_seed.target_code,hg_seed.priority,hg_seed.policy_json
FROM JSON_TABLE(@hg_membership_benefit_bindings_v1, '$[*]' COLUMNS (
    benefit_code VARCHAR(64) PATH '$[0]',
    target_type VARCHAR(8) PATH '$[1]',
    target_code VARCHAR(64) PATH '$[2]',
    priority SMALLINT UNSIGNED PATH '$[3]',
    policy_json JSON PATH '$[4]'
)) AS hg_seed
WHERE @hg_membership_benefit_v1_created = 1;
SET @hg_membership_benefit_configs_v1 = NULL, @hg_membership_benefit_bindings_v1 = NULL, @hg_membership_benefit_v1_created = NULL;
COMMIT;
