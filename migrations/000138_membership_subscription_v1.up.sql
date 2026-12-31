-- 扩展 000136 的付费会员结构。旧订阅和流水的合并期限继续供兼容读取，固定授权段只由可核验的订单项或审批产生。
-- 现有三张业务表的 ALTER 需在发布前评估元数据锁、表重建空间和复制延迟。
CREATE TABLE membership_plan_policies (
    policy_version BIGINT UNSIGNED NOT NULL COMMENT '套餐政策版本，从 1 起按发布顺序分配',
    upgrade_rate_cent_per_day INT UNSIGNED NOT NULL COMMENT 'VIP 升级 SVIP 差价率，每 86400 秒的整数人民币分',
    quote_ttl_seconds INT UNSIGNED NOT NULL COMMENT '会员报价从签发起的有效秒数',
    payment_ttl_seconds INT UNSIGNED NOT NULL COMMENT '会员订单从创建起的支付期限秒数',
    status VARCHAR(12) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'DRAFT 待发布，PUBLISHED 已审批发布',
    effective_at DATETIME(3) NULL COMMENT '发布版本的生效起点，UTC 毫秒，草稿为空',
    approval_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '已发布政策的审批业务 ID，草稿为空',
    checksum BINARY(32) NOT NULL COMMENT '规范化政策快照内容的 SHA-256 摘要',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '版本入库时间，UTC 毫秒',
    PRIMARY KEY (policy_version),
    KEY idx_membership_plan_policy_effective (status,effective_at DESC,policy_version DESC),
    CONSTRAINT chk_membership_plan_policy CHECK (
        policy_version > 0 AND upgrade_rate_cent_per_day > 0 AND quote_ttl_seconds > 0 AND payment_ttl_seconds > 0
        AND ((status='DRAFT' AND effective_at IS NULL AND approval_id IS NULL)
          OR (status='PUBLISHED' AND effective_at IS NOT NULL AND approval_id IS NOT NULL AND approval_id<>''))
    )
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='追加式付费套餐政策版本，按生效时间读取已审批版本';

CREATE TABLE membership_plan_versions (
    plan_code VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '平台会员套餐稳定编码',
    version BIGINT UNSIGNED NOT NULL COMMENT '该套餐的不可变快照版本',
    membership_type VARCHAR(8) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '套餐授予的档位 vip 或 svip',
    duration_days SMALLINT UNSIGNED NOT NULL COMMENT '常规购买或续费的天数，一天等于 86400 秒',
    sku_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '该版本绑定的商城 SKU，历史无唯一绑定或停售可为空',
    policy_version BIGINT UNSIGNED NULL COMMENT '关联的套餐政策版本，000136 兼容快照为空',
    legacy_price_cent BIGINT UNSIGNED NULL COMMENT '仅保留 000136 旧套餐的整数人民币分标价，成交按商城报价冻结',
    enabled BOOLEAN NOT NULL COMMENT '该版本的销售开关，1 可售，0 停售',
    sort_order SMALLINT UNSIGNED NOT NULL COMMENT '套餐展示排序，升序',
    status VARCHAR(12) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'LEGACY 兼容快照，DRAFT 待发布，PUBLISHED 已审批发布',
    effective_at DATETIME(3) NULL COMMENT '发布版本的生效起点，UTC 毫秒，草稿或未知历史生效时间为空',
    approval_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '已发布版本对应的审批业务 ID，草稿和兼容快照为空',
    checksum BINARY(32) NOT NULL COMMENT '规范化套餐快照内容的 SHA-256 摘要',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '快照入库时间，UTC 毫秒',
    PRIMARY KEY (plan_code,version),
    KEY idx_membership_plan_version_effective (plan_code,status,effective_at DESC,version DESC),
    KEY idx_membership_plan_version_policy (policy_version),
    CONSTRAINT fk_membership_plan_version_policy FOREIGN KEY (policy_version) REFERENCES membership_plan_policies (policy_version),
    CONSTRAINT chk_membership_plan_version CHECK (
        version > 0 AND membership_type IN ('vip','svip') AND duration_days > 0 AND enabled IN (0,1)
        AND ((status='LEGACY' AND policy_version IS NULL AND legacy_price_cent IS NOT NULL AND legacy_price_cent > 0
              AND effective_at IS NULL AND approval_id IS NULL)
          OR (status='DRAFT' AND legacy_price_cent IS NULL AND effective_at IS NULL AND approval_id IS NULL)
          OR (status='PUBLISHED' AND policy_version IS NOT NULL AND legacy_price_cent IS NULL
              AND effective_at IS NOT NULL AND approval_id IS NOT NULL AND approval_id<>''
              AND (enabled=0 OR (sku_id IS NOT NULL AND sku_id<>''))))
    )
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='不可变套餐与 SKU 版本快照，当前商城 SKU 报价持有成交价权威';

-- 隔离验收示例政策。读取已审批版本的销售路径应仅选 PUBLISHED，运营发布时追加新版本。
INSERT INTO membership_plan_policies
    (policy_version,upgrade_rate_cent_per_day,quote_ttl_seconds,payment_ttl_seconds,status,checksum)
SELECT 1,35,300,900,'DRAFT',UNHEX(SHA2(CAST(JSON_ARRAY(1,35,300,900,'DRAFT',NULL,NULL) AS CHAR CHARACTER SET utf8mb4),256))
FROM (SELECT 1 AS policy_version) seed
LEFT JOIN membership_plan_policies p ON p.policy_version=seed.policy_version
WHERE p.policy_version IS NULL;

-- 套餐和 SKU 为小型配置表。复制当前可证实的套餐字段，只在该版本有唯一 SKU 绑定时冻结 SKU。
INSERT INTO membership_plan_versions
    (plan_code,version,membership_type,duration_days,sku_id,legacy_price_cent,enabled,sort_order,status,checksum)
SELECT p.plan_code,p.version,p.membership_type,p.duration_days,b.sku_id,p.price_cent,p.enabled,p.sort_order,'LEGACY',
       UNHEX(SHA2(CAST(JSON_ARRAY(p.plan_code,p.version,p.membership_type,p.duration_days,b.sku_id,
                                  NULL,p.price_cent,p.enabled,p.sort_order,'LEGACY',NULL,NULL) AS CHAR CHARACTER SET utf8mb4),256))
FROM membership_plans p
LEFT JOIN (
    SELECT plan_code,plan_version,MIN(sku_id) AS sku_id
    FROM membership_plan_sku
    GROUP BY plan_code,plan_version
    HAVING COUNT(*)=1
) b ON b.plan_code=p.plan_code AND b.plan_version=p.version
LEFT JOIN membership_plan_versions v ON v.plan_code=p.plan_code AND v.version=p.version
WHERE v.plan_code IS NULL;

-- 发布追加新版本。已有报价可按原版本重放，维护动作也不能改写或删除快照。
CREATE TRIGGER trg_membership_plan_policy_no_update BEFORE UPDATE ON membership_plan_policies
FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='会员套餐政策只能追加新版本';
CREATE TRIGGER trg_membership_plan_policy_no_delete BEFORE DELETE ON membership_plan_policies
FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='会员套餐政策版本须保留';
CREATE TRIGGER trg_membership_plan_version_no_update BEFORE UPDATE ON membership_plan_versions
FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='会员套餐快照只能追加新版本';
CREATE TRIGGER trg_membership_plan_version_no_delete BEFORE DELETE ON membership_plan_versions
FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='会员套餐版本快照须保留';

-- 商城持有报价源及成交事实，会员按 commerce_quote_id 核验买家、SKU、金额、版本和截止时间。
CREATE TABLE membership_purchase_quotes (
    user_id VARCHAR(255) NOT NULL COMMENT '报价买家，长度和排序规则与 users.user_id 一致',
    quote_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '会员报价业务 ID，供本用户确认建单',
    commerce_quote_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '权威 commerce_sim_quote.quote_id，会员侧一对一绑定',
    plan_code VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '报价时冻结的平台套餐编码',
    plan_version BIGINT UNSIGNED NOT NULL COMMENT '报价时冻结的套餐版本',
    policy_version BIGINT UNSIGNED NOT NULL COMMENT '报价时适用的套餐政策版本',
    sku_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '商城报价对应的已审核平台会员卡 SKU',
    membership_type VARCHAR(8) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '本次报价承诺的 vip 或 svip 档位',
    duration_days SMALLINT UNSIGNED NOT NULL COMMENT '购买或续费增加天数，升级不延长有效期时为 0',
    quote_kind VARCHAR(12) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'NEW 新购，RENEW 续费，UPGRADE 差价升级',
    price_cent BIGINT UNSIGNED NOT NULL COMMENT '商城权威报价冻结的应付整数人民币分',
    currency CHAR(3) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '冻结报价币种，当前仅支持 CNY',
    agreement_version VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '建单确认时需要匹配的会员协议版本',
    expected_version BIGINT UNSIGNED NOT NULL COMMENT '报价时订阅快照版本，尚无订阅时为 0',
    expected_entitlement_end DATETIME(3) NULL COMMENT '预计权益截止 UTC 毫秒，升级为原 VIP 授权截止，新购可空',
    dependency_grant_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '升级依赖的本用户唯一有效 VIP 授权 ID，其他报价为空',
    upgrade_rate_cent_per_day INT UNSIGNED NULL COMMENT '冻结的升级差价率，整数人民币分每天，其他报价为空',
    remaining_seconds BIGINT UNSIGNED NULL COMMENT '按报价时刻向上取整的原 VIP 剩余秒数，其他报价为空',
    quoted_at DATETIME(3) NOT NULL COMMENT '权威报价与升级差价计算的 UTC 毫秒时刻',
    expires_at DATETIME(3) NOT NULL COMMENT '报价失效的 UTC 毫秒时刻，该时刻不可建单',
    consumed_order_key VARCHAR(128) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '建单锁定的一次性订单幂等键，未消费为空',
    consumed_at DATETIME(3) NULL COMMENT '锁定建单键的 UTC 毫秒时刻，未消费为空',
    version BIGINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '报价状态版本，绑定建单键时递增',
    PRIMARY KEY (user_id,quote_id),
    UNIQUE KEY uk_membership_quote_commerce (commerce_quote_id),
    UNIQUE KEY uk_membership_quote_order_key (user_id,consumed_order_key),
    CONSTRAINT chk_membership_purchase_quote CHECK (
        quote_id<>'' AND commerce_quote_id<>'' AND plan_version > 0 AND policy_version > 0 AND version > 0
        AND membership_type IN ('vip','svip') AND price_cent BETWEEN 1 AND 9223372036854775807
        AND currency='CNY' AND agreement_version<>'' AND quoted_at < expires_at
        AND ((consumed_order_key IS NULL AND consumed_at IS NULL)
          OR (consumed_order_key IS NOT NULL AND consumed_order_key<>'' AND consumed_at IS NOT NULL
              AND consumed_at >= quoted_at AND consumed_at < expires_at))
    ),
    CONSTRAINT chk_membership_purchase_quote_upgrade CHECK (
        (quote_kind='UPGRADE' AND membership_type='svip' AND duration_days=0
         AND dependency_grant_id IS NOT NULL AND dependency_grant_id<>''
         AND upgrade_rate_cent_per_day IS NOT NULL AND upgrade_rate_cent_per_day > 0
         AND remaining_seconds IS NOT NULL AND remaining_seconds > 0
         AND expected_entitlement_end IS NOT NULL AND expected_entitlement_end > quoted_at)
        OR (quote_kind IN ('NEW','RENEW') AND duration_days > 0 AND dependency_grant_id IS NULL
            AND upgrade_rate_cent_per_day IS NULL AND remaining_seconds IS NULL
            AND (quote_kind='NEW' OR (expected_entitlement_end IS NOT NULL AND expected_entitlement_end > quoted_at)))
    )
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='会员报价扩展，保存权益预期和升级差价，商城保有交易报价权威';

-- 请求记录和未决槽在同一用户事务建立。终态只释放槽，保留请求键和报价键供迟到重试。
CREATE TABLE membership_reservation_records (
    user_id VARCHAR(255) NOT NULL COMMENT '请求所属用户及分片键，与订阅主行一致',
    reservation_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '本次预约的稳定业务 ID',
    request_key VARCHAR(128) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '本用户会员建单请求的永久幂等键',
    payload_hash BINARY(32) NOT NULL COMMENT '规范化报价 ID 和协议版本等非敏感请求参数的 SHA-256 摘要',
    quote_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '本次预约使用的会员报价业务 ID',
    order_key VARCHAR(128) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '调用交易建单前持久化的订单幂等键',
    order_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '交易建单成功后的原订单业务 ID，待确认时为空',
    terminal_status VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '未终结为空，COMPLETED 已履约，CLOSED 已关单，REVOKED 已撤销，FAILED 已确认建单失败',
    finished_at DATETIME(3) NULL COMMENT '确认预约终态并释放未决槽的 UTC 毫秒时刻，未终结为空',
    version BIGINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '请求记录的版本，绑定订单或终结时递增',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '首次请求持久化时间，UTC 毫秒',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '绑定原订单或确认终态的时间，UTC 毫秒',
    PRIMARY KEY (user_id,reservation_id),
    UNIQUE KEY uk_membership_reservation_request (user_id,request_key),
    UNIQUE KEY uk_membership_reservation_quote (user_id,quote_id),
    UNIQUE KEY uk_membership_reservation_order_key (user_id,order_key),
    UNIQUE KEY uk_membership_reservation_order (order_id),
    CONSTRAINT chk_membership_reservation_record CHECK (
        reservation_id<>'' AND request_key<>'' AND quote_id<>'' AND order_key<>'' AND version > 0
        AND ((terminal_status IS NULL AND finished_at IS NULL)
          OR (terminal_status IS NOT NULL AND terminal_status IN ('COMPLETED','CLOSED','REVOKED','FAILED') AND finished_at IS NOT NULL))
    )
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='持久会员建单请求与订单结果，终态后保留原请求和业务唯一键';

CREATE TABLE membership_purchase_reservations (
    user_id VARCHAR(255) NOT NULL COMMENT '未决预约所属用户，主键限制每人同时只有一个槽',
    reservation_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '同用户持久请求记录 ID，报价、请求摘要及订单从该记录读取',
    status VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'RESERVED 已预占，ORDER_BOUND 已绑订单，RECONCILING 正核对交易终态',
    expires_at DATETIME(3) NOT NULL COMMENT '到期启动交易终态对账的 UTC 毫秒时刻，超时不直接释放',
    expected_version BIGINT UNSIGNED NOT NULL COMMENT '预约依据的订阅快照版本，初始订阅版本为 0',
    version BIGINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '未决预约的状态版本，用于并发核对和释放',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '预占槽时间，UTC 毫秒',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '最近预约状态变更时间，UTC 毫秒',
    PRIMARY KEY (user_id),
    KEY idx_membership_reservation_due (status,expires_at,user_id),
    KEY idx_membership_reservation_record (user_id,reservation_id),
    CONSTRAINT fk_membership_reservation_record FOREIGN KEY (user_id,reservation_id)
        REFERENCES membership_reservation_records (user_id,reservation_id),
    CONSTRAINT chk_membership_reservation CHECK (version > 0 AND status IN ('RESERVED','ORDER_BOUND','RECONCILING'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='用户级未决会员购买槽，持有至商城确认终态';

CREATE TABLE membership_subscription_grants (
    user_id VARCHAR(255) NOT NULL COMMENT '原始授予的会员用户及分片键',
    grant_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '本用户下固定授权段的稳定 ID',
    order_item_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '商城原订单项 ID，审批发放为空，同一用户同一订单项仅授予一次',
    source_grant_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '人工发放对应的审批授予业务键，订单发放为空',
    tier VARCHAR(8) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '原始固定授权段的档位 vip 或 svip',
    starts_at DATETIME(3) NOT NULL COMMENT '固定授权段 UTC 毫秒起点，包含该时刻',
    ends_at DATETIME(3) NOT NULL COMMENT '固定授权段 UTC 毫秒截止，不包含该时刻',
    status VARCHAR(12) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'GRANTED 已授予，REVOKED 已撤销，生效或到期按区间派生',
    plan_code VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '冻结的成交套餐编码，不依赖套餐的审批授予为空',
    plan_version BIGINT UNSIGNED NULL COMMENT '冻结的成交套餐版本，无套餐的审批授予为空',
    price_cent BIGINT UNSIGNED NOT NULL COMMENT '授予时冻结的实付整数人民币分，审批赠送为 0',
    currency CHAR(3) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '实付快照币种，当前仅支持 CNY',
    payload_hash BINARY(32) NOT NULL COMMENT '规范化订单履约或审批参数的 SHA-256 摘要，重放时核对',
    revoked_at DATETIME(3) NULL COMMENT '确认撤销的 UTC 毫秒时刻，尚未撤销为空',
    revoke_reason VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '稳定撤销原因码，尚未撤销为空',
    version BIGINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '授权状态版本，撤销时递增',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '授予提交时间，UTC 毫秒',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '最近授权状态变化时间，UTC 毫秒',
    PRIMARY KEY (user_id,grant_id),
    UNIQUE KEY uk_membership_sub_grant_item (user_id,order_item_id),
    UNIQUE KEY uk_membership_sub_grant_source (user_id,source_grant_id),
    KEY idx_membership_sub_grant_window (user_id,status,starts_at,ends_at),
    CONSTRAINT chk_membership_sub_grant CHECK (
        grant_id<>'' AND version > 0 AND tier IN ('vip','svip') AND starts_at < ends_at AND currency='CNY'
        AND ((plan_code IS NULL AND plan_version IS NULL)
          OR (plan_code IS NOT NULL AND plan_code<>'' AND plan_version IS NOT NULL AND plan_version > 0))
        AND ((order_item_id IS NOT NULL AND order_item_id<>'' AND source_grant_id IS NULL AND plan_code IS NOT NULL AND price_cent > 0)
          OR (order_item_id IS NULL AND source_grant_id IS NOT NULL AND source_grant_id<>'' AND price_cent=0))
        AND ((status='GRANTED' AND revoked_at IS NULL AND revoke_reason IS NULL)
          OR (status='REVOKED' AND revoked_at IS NOT NULL AND revoke_reason IS NOT NULL AND revoke_reason<>''))
    )
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='固定会员授权段，撤销保留原承诺区间与订单项或审批唯一键';

-- 同用户外键保留原授权。写事务还需验证原段为有效 VIP 且截止等于覆盖层截止，并处理联合撤销。
CREATE TABLE membership_subscription_overlays (
    user_id VARCHAR(255) NOT NULL COMMENT '升级覆盖层所属用户及分片键，与原 VIP 授权相同',
    overlay_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '本用户下独立升级覆盖层的稳定 ID',
    order_item_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '商城升级订单项唯一业务 ID',
    base_grant_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '本用户本次升级依赖的原 VIP 授权 ID',
    starts_at DATETIME(3) NOT NULL COMMENT '实际升级生效的 UTC 毫秒时刻，包含该时刻',
    ends_at DATETIME(3) NOT NULL COMMENT '原 VIP 授权截止的 UTC 毫秒时刻，不包含该时刻',
    status VARCHAR(12) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'GRANTED 已授予 SVIP 覆盖，REVOKED 已撤销',
    plan_code VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '升级成交时冻结的目标 SVIP 套餐编码',
    plan_version BIGINT UNSIGNED NOT NULL COMMENT '升级成交时冻结的目标套餐版本',
    policy_version BIGINT UNSIGNED NOT NULL COMMENT '升级成交所用的套餐政策版本',
    upgrade_rate_cent_per_day INT UNSIGNED NOT NULL COMMENT '报价时冻结的升级差价率，整数人民币分每天',
    quoted_at DATETIME(3) NOT NULL COMMENT '计算升级差价的 UTC 毫秒时刻',
    remaining_seconds BIGINT UNSIGNED NOT NULL COMMENT '报价时向上取整的原 VIP 剩余秒数',
    expected_version BIGINT UNSIGNED NOT NULL COMMENT '报价到升级履约所核对的订阅快照版本',
    price_cent BIGINT UNSIGNED NOT NULL COMMENT '冻结的实付升级差价，整数人民币分',
    currency CHAR(3) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '升级差价币种，当前仅支持 CNY',
    payload_hash BINARY(32) NOT NULL COMMENT '规范化升级履约参数的 SHA-256 摘要，重放时核对',
    revoked_at DATETIME(3) NULL COMMENT '确认撤销覆盖层的 UTC 毫秒时刻，尚未撤销为空',
    revoke_reason VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '稳定撤销原因码，尚未撤销为空',
    version BIGINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '覆盖层的状态版本，撤销时递增',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '升级提交时间，UTC 毫秒',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '最近覆盖状态变化时间，UTC 毫秒',
    PRIMARY KEY (user_id,overlay_id),
    UNIQUE KEY uk_membership_sub_overlay_item (user_id,order_item_id),
    KEY idx_membership_sub_overlay_base (user_id,base_grant_id),
    KEY idx_membership_sub_overlay_window (user_id,status,starts_at,ends_at),
    CONSTRAINT fk_membership_sub_overlay_base FOREIGN KEY (user_id,base_grant_id)
        REFERENCES membership_subscription_grants (user_id,grant_id),
    CONSTRAINT chk_membership_sub_overlay CHECK (
        overlay_id<>'' AND order_item_id<>'' AND plan_code<>'' AND version > 0 AND plan_version > 0 AND policy_version > 0
        AND quoted_at <= starts_at AND starts_at < ends_at AND remaining_seconds > 0 AND upgrade_rate_cent_per_day > 0
        AND price_cent BETWEEN 1 AND 9223372036854775807 AND currency='CNY'
        AND ((status='GRANTED' AND revoked_at IS NULL AND revoke_reason IS NULL)
          OR (status='REVOKED' AND revoked_at IS NOT NULL AND revoke_reason IS NOT NULL AND revoke_reason<>''))
    )
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='VIP 转 SVIP 的独立覆盖层，原 VIP 授权及结束时间持续保留';

-- 退款事实可先于履约落库，订单 ID 尚未核对时按原订单项去重并阻止有效授权。
CREATE TABLE membership_subscription_refund_facts (
    user_id VARCHAR(255) NOT NULL COMMENT '退款影响的用户及分片键',
    order_item_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '交易权威原订单项 ID，重复退款通知归并到此键',
    order_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '已核对的交易原订单 ID，待对账时可空',
    refund_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '交易权威最近退款业务 ID，未知时可空',
    status VARCHAR(12) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'PENDING 待核对或处理，CONFIRMED 已退款，CLOSED 退款请求已关闭',
    latest_refund_version BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '交易原订单项的最近退款版本，尚无确权版本为 0',
    cumulative_refund_cent BIGINT UNSIGNED NULL COMMENT '交易权威累计退款的整数人民币分，未知时为空',
    payload_hash BINARY(32) NOT NULL COMMENT '规范化退款事实的 SHA-256 摘要，供同版本重放核对',
    occurred_at DATETIME(3) NOT NULL COMMENT '原退款事实的 UTC 毫秒时刻',
    version BIGINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '本地退款事实状态版本，事实变化时递增',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '首次收到退款事实的 UTC 毫秒时刻',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '最后核对退款事实的 UTC 毫秒时刻',
    PRIMARY KEY (user_id,order_item_id),
    KEY idx_membership_sub_refund_user_state (user_id,status,order_item_id),
    CONSTRAINT chk_membership_sub_refund_fact CHECK (
        order_item_id<>'' AND version > 0 AND status IN ('PENDING','CONFIRMED','CLOSED')
        AND (status<>'CONFIRMED' OR (latest_refund_version > 0 AND refund_id IS NOT NULL AND refund_id<>''
                                    AND cumulative_refund_cent IS NOT NULL))
    )
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='订单项级持久退款事实，支持先退款后开通及未决退款对账';

-- 旧读取仍可按原状态和到期索引工作。后续版本兼容读取空时刻后才能写入新的无当前权益快照。
ALTER TABLE membership_subscriptions
    DROP CHECK chk_membership_sub_status,
    MODIFY COLUMN status VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT 'normal' COMMENT 'normal 为旧状态，none 无订阅，active 生效中，scheduled 待生效，expired 到期，revoked 已撤销',
    MODIFY COLUMN effective_at DATETIME(3) NULL COMMENT '当前付费权益生效 UTC 毫秒时刻，无当前权益时可为空',
    MODIFY COLUMN expire_at DATETIME(3) NULL COMMENT '当前付费权益连续区间截止 UTC 毫秒，无当前权益时可为空',
    ADD COLUMN next_change_at DATETIME(3) NULL COMMENT '最近需重算状态的 UTC 毫秒边界，未知旧数据或无边界为空',
    ADD COLUMN next_segment JSON NULL COMMENT '下一有效授权段的用户快照，含授权 ID、档位及起止 UTC 毫秒时刻，无待生效段时为空',
    ADD COLUMN ledger_seq BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '用户级最后一个订阅流水 seq，尚未使用用户序列时为 0',
    ADD KEY idx_membership_sub_next_change (status,next_change_at,user_id),
    ADD CONSTRAINT chk_membership_sub_status CHECK (
        (status IN ('normal','none','expired','revoked','scheduled') AND membership_type='normal')
        OR (status='active' AND membership_type IN ('vip','svip') AND effective_at IS NOT NULL AND expire_at IS NOT NULL)
    );

-- 保留 000136 的订单和订单项唯一键。新报价绑定时冻结可独立重放的履约参数。
ALTER TABLE membership_order_fulfillment
    DROP CHECK chk_membership_fulfillment,
    MODIFY COLUMN duration_days SMALLINT UNSIGNED NOT NULL COMMENT '成交增加的固定有效天数，新差价升级为 0，旧履约值保留',
    MODIFY COLUMN status VARCHAR(20) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'PENDING_PAYMENT 待支付，PENDING 待处理，PROCESSING 履约中，COMPLETED 已履约，FAILED 履约失败，REFUNDING 退款处理中，CLOSED 或 CANCELLED 已关闭，REVOKED 已撤销',
    ADD COLUMN version BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '履约状态版本，0 表示旧写入尚未使用版本',
    ADD COLUMN payload_hash BINARY(32) NULL COMMENT '规范化履约请求的 SHA-256 摘要，旧记录未核验时为空',
    ADD COLUMN quote_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '冻结的会员报价 ID，旧订单无会员专属报价时为空',
    ADD COLUMN policy_version BIGINT UNSIGNED NULL COMMENT '冻结的套餐政策版本，旧订单未知时为空',
    ADD COLUMN sku_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '冻结的成交 SKU ID，旧记录无可信快照时为空',
    ADD COLUMN currency CHAR(3) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '冻结的成交币种，当前仅 CNY，旧记录未显式保存时为空',
    ADD COLUMN agreement_version VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '已确认的会员协议版本，旧订单未知时为空',
    ADD COLUMN expected_version BIGINT UNSIGNED NULL COMMENT '建单冻结的订阅快照预期版本，旧订单未知时为空',
    ADD COLUMN expected_entitlement_end DATETIME(3) NULL COMMENT '报价冻结的权益截止 UTC 毫秒时刻，升级为原 VIP 授权截止，旧订单或无承诺时为空',
    ADD COLUMN dependency_grant_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '冻结的升级所依赖的原 VIP 授权 ID，非升级或旧记录未知时为空',
    ADD COLUMN upgrade_rate_cent_per_day INT UNSIGNED NULL COMMENT '冻结的升级差价率，整数人民币分每天，非升级或旧记录未知时为空',
    ADD COLUMN remaining_seconds BIGINT UNSIGNED NULL COMMENT '差价计算考虑的原 VIP 剩余秒数，非升级或旧记录未知时为空',
    ADD COLUMN quoted_at DATETIME(3) NULL COMMENT '冻结的报价和差价计算时刻，UTC 毫秒，旧记录未知时为空',
    ADD COLUMN latest_refund_version BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '此履约行已采用的权威退款版本，未核对为 0',
    ADD COLUMN refund_fact JSON NULL COMMENT '此履约行已采用的退款事实快照，含权威退款 ID、金额及状态，未核对时为空',
    ADD COLUMN grant_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '此订单项完成开通或续费的授权 ID，未发放或旧记录未知时为空',
    ADD COLUMN overlay_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '此订单项完成升级的覆盖层 ID，未升级或旧记录未知时为空',
    ADD UNIQUE KEY uk_membership_fulfillment_quote (user_id,quote_id),
    ADD CONSTRAINT chk_membership_fulfillment CHECK (
        membership_type IN ('vip','svip') AND quote_kind IN ('NEW','RENEW','UPGRADE')
        AND (duration_days > 0 OR (quote_kind='UPGRADE' AND quote_id IS NOT NULL))
        AND status IN ('PENDING_PAYMENT','PENDING','PROCESSING','COMPLETED','FAILED','REFUNDING','CLOSED','CANCELLED','REVOKED')
        AND (latest_refund_version=0 OR refund_fact IS NOT NULL)
        AND (grant_id IS NULL OR quote_kind IN ('NEW','RENEW')) AND (overlay_id IS NULL OR quote_kind='UPGRADE')
    ),
    ADD CONSTRAINT chk_membership_fulfillment_v1_snapshot CHECK (
        quote_id IS NULL OR (quote_id<>'' AND version > 0 AND payload_hash IS NOT NULL
            AND policy_version IS NOT NULL AND policy_version > 0 AND sku_id IS NOT NULL AND sku_id<>''
            AND currency IS NOT NULL AND currency='CNY' AND agreement_version IS NOT NULL AND agreement_version<>''
            AND expected_version IS NOT NULL AND quoted_at IS NOT NULL AND price_cent BETWEEN 1 AND 9223372036854775807
            AND ((quote_kind='UPGRADE' AND membership_type='svip' AND duration_days=0
                  AND dependency_grant_id IS NOT NULL AND dependency_grant_id<>''
                  AND upgrade_rate_cent_per_day IS NOT NULL AND upgrade_rate_cent_per_day > 0
                  AND remaining_seconds IS NOT NULL AND remaining_seconds > 0
                  AND expected_entitlement_end IS NOT NULL AND expected_entitlement_end > quoted_at)
              OR (quote_kind IN ('NEW','RENEW') AND dependency_grant_id IS NULL AND upgrade_rate_cent_per_day IS NULL
                  AND remaining_seconds IS NULL AND (quote_kind='NEW' OR (expected_entitlement_end IS NOT NULL AND expected_entitlement_end > quoted_at)))))
    );

-- 新流水以用户序列游标查询，旧全局 ledger_id 和原唯一键继续支持历史查询。
ALTER TABLE membership_subscription_ledgers
    MODIFY COLUMN order_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '触发变更的商城原订单 ID，审批发放或状态重算等无订单事件为空',
    MODIFY COLUMN order_item_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL DEFAULT '' COMMENT '商城原订单项 ID，旧记录缺失时为空串，无订单项的新流水可为空',
    MODIFY COLUMN effective_at DATETIME(3) NULL COMMENT '变更后当前权益的生效 UTC 毫秒时刻，无当前权益时可为空',
    MODIFY COLUMN expire_at DATETIME(3) NULL COMMENT '变更后当前连续权益的截止 UTC 毫秒时刻，无当前权益时可为空',
    ADD COLUMN seq BIGINT UNSIGNED NULL COMMENT '用户内递增流水序列，兼容期尚未回填的旧流水为空',
    ADD COLUMN grant_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '动作关联的固定授权段 ID，不适用或旧记录未知时为空',
    ADD COLUMN overlay_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '动作关联的升级覆盖层 ID，不适用或旧记录未知时为空',
    ADD COLUMN event_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '触发动作的可信源事件 ID，旧记录或无来源事件时为空',
    ADD COLUMN payload_hash BINARY(32) NULL COMMENT '规范化流水动作参数的 SHA-256 摘要，旧记录未核对时为空',
    ADD COLUMN before_snapshot JSON NULL COMMENT '动作前订阅状态快照，含档位、有效期与版本，旧记录缺失时为空',
    ADD COLUMN after_snapshot JSON NULL COMMENT '动作后订阅状态快照，含档位、有效期与版本，旧记录缺失时为空',
    ADD COLUMN reason VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NULL COMMENT '变更原因的稳定业务码，未知或无专门原因时为空',
    ADD UNIQUE KEY uk_membership_sub_ledger_seq (user_id,seq),
    ADD KEY idx_membership_sub_ledger_time (user_id,created_at,seq),
    ADD CONSTRAINT chk_membership_sub_ledger_seq CHECK (seq IS NULL OR seq > 0);
