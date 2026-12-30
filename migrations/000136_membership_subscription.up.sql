CREATE TABLE membership_plans (
    plan_code VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '平台会员套餐稳定编码，如 VIP_30D',
    membership_type VARCHAR(8) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '付费会员档位：vip 或 svip',
    duration_days SMALLINT UNSIGNED NOT NULL COMMENT '本次购买增加的有效天数，正整数',
    price_cent BIGINT UNSIGNED NOT NULL COMMENT '整数人民币分标准售价，大于 0',
    version BIGINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '套餐参数版本，订单报价固定此版本',
    sort_order SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '展示排序，升序',
    enabled BOOLEAN NOT NULL DEFAULT TRUE COMMENT '1 可购买，0 停止新报价',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '创建时间，UTC 毫秒',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '最近修改时间，UTC 毫秒',
    PRIMARY KEY (plan_code),
    CONSTRAINT chk_membership_plan CHECK (membership_type IN ('vip','svip') AND duration_days > 0 AND price_cent > 0 AND version > 0 AND enabled IN (0,1))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='平台 VIP 与 SVIP 付费会员套餐';

CREATE TABLE membership_plan_sku (
    sku_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '商城已审核会员卡 SKU 业务 ID，只可绑定一个平台套餐',
    plan_code VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '绑定的平台套餐稳定编码',
    plan_version BIGINT UNSIGNED NOT NULL COMMENT '绑定时套餐版本，报价时再次核对当前版本',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '绑定时间，UTC 毫秒',
    PRIMARY KEY (sku_id),
    KEY idx_membership_plan_sku_plan (plan_code,sku_id),
    CONSTRAINT chk_membership_plan_sku_version CHECK (plan_version > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='平台套餐与商城会员卡 SKU 的受控映射，区别于商家店铺会员方案';

CREATE TABLE membership_subscriptions (
    user_id VARCHAR(255) NOT NULL COMMENT '用户权威 user_id，一人一当前状态行',
    membership_type VARCHAR(8) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT 'normal' COMMENT '最近档位 normal、vip 或 svip',
    status VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT 'normal' COMMENT 'normal、active 或 expired，生效仍需核验时间',
    effective_at DATETIME(3) NOT NULL COMMENT '当前付费周期生效 UTC 毫秒时刻',
    expire_at DATETIME(3) NOT NULL COMMENT '累计到期 UTC 毫秒时刻，区间左闭右开',
    paid_price_cent BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '最近一次档位履约实付整数人民币分，供升级差价折算',
    paid_duration_days SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '最近一次档位履约天数，供升级差价折算',
    version BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '每次开通、续期、升级或撤销递增的状态版本',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '首次付费状态创建时间，UTC 毫秒',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '最近状态变更时间，UTC 毫秒',
    PRIMARY KEY (user_id),
    KEY idx_membership_sub_status_expire (status,expire_at,user_id),
    CONSTRAINT chk_membership_sub_status CHECK ((status IN ('normal','expired') AND membership_type='normal') OR (status='active' AND membership_type IN ('vip','svip')))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='当前付费会员快照；所有权益仍按当前时间判断有效期';

CREATE TABLE membership_subscription_ledgers (
    ledger_id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '不可变开通变更流水序号',
    user_id VARCHAR(255) NOT NULL COMMENT '会员所属用户标识',
    order_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '触发本次变更的商城订单业务 ID',
    order_item_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '原订单明细 ID；开通或撤销分别冻结',
    fulfillment_key VARCHAR(128) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '履约唯一标识，如 orderItemId:membership_fulfillment 或撤销键',
    change_type VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'ACTIVATE、RENEW、UPGRADE 或 REVOKE',
    membership_type VARCHAR(8) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '本次对应档位 vip 或 svip',
    duration_days INT NOT NULL COMMENT '本次增加的有效天数，撤销为负整数',
    amount_cent BIGINT NOT NULL COMMENT '本次实付整数人民币分，退款冲正为负数',
    effective_at DATETIME(3) NOT NULL COMMENT '变更后状态生效时刻，UTC 毫秒',
    expire_at DATETIME(3) NOT NULL COMMENT '变更后累计到期时刻，UTC 毫秒',
    subscription_version BIGINT UNSIGNED NOT NULL COMMENT '变更后的订阅快照版本',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '流水落库时间，UTC 毫秒',
    PRIMARY KEY (ledger_id),
    UNIQUE KEY uk_membership_sub_ledger_fulfillment (fulfillment_key),
    UNIQUE KEY uk_membership_sub_order_change (order_id,change_type),
    KEY idx_membership_sub_ledger_user (user_id,ledger_id DESC),
    CONSTRAINT chk_membership_sub_ledger CHECK (change_type IN ('ACTIVATE','RENEW','UPGRADE','REVOKE') AND membership_type IN ('vip','svip'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='追加式付费会员开通、续期、升级与退款撤销流水';

CREATE TABLE membership_order_fulfillment (
    order_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '商城统一订单 ID，一单一平台会员履约',
    order_item_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '统一订单明细 ID',
    fulfillment_key VARCHAR(128) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'order_item_id 加 :membership_fulfillment 唯一幂等键',
    user_id VARCHAR(255) NOT NULL COMMENT '下单买家身份',
    plan_code VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '成交时固定的套餐编码',
    plan_version BIGINT UNSIGNED NOT NULL COMMENT '成交时固定的套餐参数版本',
    membership_type VARCHAR(8) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '成交档位 vip 或 svip',
    duration_days SMALLINT UNSIGNED NOT NULL COMMENT '成交有效期天数',
    price_cent BIGINT UNSIGNED NOT NULL COMMENT '本订单实付人民币分，升级单已扣除差价',
    quote_kind VARCHAR(12) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'NEW、RENEW 或 UPGRADE 报价类型',
    status VARCHAR(20) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'PENDING_PAYMENT、PENDING、COMPLETED、FAILED、CLOSED 或 REVOKED',
    attempts SMALLINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '虚拟履约尝试次数，有界重试策略控制',
    next_attempt_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '下次允许补偿履约的 UTC 时刻',
    failure_code VARCHAR(48) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '内部稳定失败码，不存 SQL 或敏感内容',
    completed_at DATETIME(3) DEFAULT NULL COMMENT '会员实际开通完成时刻，UTC 毫秒；未完成或已退款为空或保留原时间',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '履约快照创建时间，UTC 毫秒',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '最近履约状态更新时间，UTC 毫秒',
    PRIMARY KEY (order_id),
    UNIQUE KEY uk_membership_fulfillment_key (fulfillment_key),
    UNIQUE KEY uk_membership_fulfillment_item (order_item_id),
    KEY idx_membership_fulfillment_queue (status,next_attempt_at,order_id),
    KEY idx_membership_fulfillment_user (user_id,order_id),
    KEY idx_membership_fulfillment_user_state (user_id,status,membership_type),
    CONSTRAINT chk_membership_fulfillment CHECK (
        membership_type IN ('vip','svip') AND quote_kind IN ('NEW','RENEW','UPGRADE') AND duration_days > 0
        AND status IN ('PENDING_PAYMENT','PENDING','COMPLETED','FAILED','CLOSED','REVOKED')
    )
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='平台会员卡虚拟履约状态；与支付状态独立查询且可重试补偿';

INSERT INTO membership_plans (plan_code, membership_type, duration_days, price_cent, version, sort_order, enabled) VALUES
    ('VIP_30D', 'vip', 30, 1500, 1, 10, TRUE),
    ('VIP_90D', 'vip', 90, 3900, 1, 20, TRUE),
    ('VIP_365D', 'vip', 365, 12800, 1, 30, TRUE),
    ('SVIP_30D', 'svip', 30, 2500, 1, 40, TRUE),
    ('SVIP_90D', 'svip', 90, 6900, 1, 50, TRUE),
    ('SVIP_365D', 'svip', 365, 21800, 1, 60, TRUE);
