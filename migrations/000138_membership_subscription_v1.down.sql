-- 仅供隔离验收或 V1 写入口尚未启用时回退。执行前停止会员配置及业务写入并确认备份。
-- 临时表主键冲突会在任何业务表 DDL 前中止，保留已产生的 V1 事实和发布配置。
CREATE TEMPORARY TABLE hg_membership_subscription_v1_rollback_guard (id TINYINT UNSIGNED NOT NULL PRIMARY KEY);
INSERT INTO hg_membership_subscription_v1_rollback_guard (id) VALUES (1);
INSERT INTO hg_membership_subscription_v1_rollback_guard (id)
SELECT 1 WHERE
    EXISTS (SELECT 1 FROM membership_purchase_quotes)
    OR EXISTS (SELECT 1 FROM membership_purchase_reservations)
    OR EXISTS (SELECT 1 FROM membership_reservation_records)
    OR EXISTS (SELECT 1 FROM membership_subscription_overlays)
    OR EXISTS (SELECT 1 FROM membership_subscription_grants)
    OR EXISTS (SELECT 1 FROM membership_subscription_refund_facts)
    OR EXISTS (SELECT 1 FROM membership_plan_policies WHERE policy_version<>1 OR status<>'DRAFT')
    OR EXISTS (
        SELECT 1 FROM membership_plan_versions v
        LEFT JOIN membership_plans p ON p.plan_code=v.plan_code AND p.version=v.version
        LEFT JOIN (
            SELECT plan_code,plan_version,MIN(sku_id) AS sku_id
            FROM membership_plan_sku
            GROUP BY plan_code,plan_version
            HAVING COUNT(*)=1
        ) b ON b.plan_code=v.plan_code AND b.plan_version=v.version
        WHERE v.status<>'LEGACY' OR p.plan_code IS NULL
           OR v.membership_type<>p.membership_type OR v.duration_days<>p.duration_days
           OR v.legacy_price_cent<>p.price_cent OR v.enabled<>p.enabled OR v.sort_order<>p.sort_order
           OR NOT (v.sku_id <=> b.sku_id)
    )
    OR EXISTS (
        SELECT 1 FROM membership_subscriptions
        WHERE status NOT IN ('normal','active','expired') OR effective_at IS NULL OR expire_at IS NULL
           OR next_change_at IS NOT NULL OR next_segment IS NOT NULL OR ledger_seq<>0
    )
    OR EXISTS (
        SELECT 1 FROM membership_order_fulfillment
        WHERE status NOT IN ('PENDING_PAYMENT','PENDING','COMPLETED','FAILED','CLOSED','REVOKED') OR duration_days=0
           OR version<>0 OR payload_hash IS NOT NULL OR quote_id IS NOT NULL OR policy_version IS NOT NULL
           OR sku_id IS NOT NULL OR currency IS NOT NULL OR agreement_version IS NOT NULL
           OR expected_version IS NOT NULL OR expected_entitlement_end IS NOT NULL OR dependency_grant_id IS NOT NULL
           OR upgrade_rate_cent_per_day IS NOT NULL OR remaining_seconds IS NOT NULL OR quoted_at IS NOT NULL
           OR latest_refund_version<>0 OR refund_fact IS NOT NULL OR grant_id IS NOT NULL OR overlay_id IS NOT NULL
    )
    OR EXISTS (
        SELECT 1 FROM membership_subscription_ledgers
        WHERE order_id IS NULL OR order_item_id IS NULL OR effective_at IS NULL OR expire_at IS NULL
           OR seq IS NOT NULL OR grant_id IS NOT NULL OR overlay_id IS NOT NULL OR event_id IS NOT NULL
           OR payload_hash IS NOT NULL OR before_snapshot IS NOT NULL OR after_snapshot IS NOT NULL OR reason IS NOT NULL
    );
DROP TEMPORARY TABLE hg_membership_subscription_v1_rollback_guard;

ALTER TABLE membership_subscription_ledgers
    DROP CHECK chk_membership_sub_ledger_seq,
    DROP INDEX uk_membership_sub_ledger_seq,
    DROP INDEX idx_membership_sub_ledger_time,
    DROP COLUMN seq,
    DROP COLUMN grant_id,
    DROP COLUMN overlay_id,
    DROP COLUMN event_id,
    DROP COLUMN payload_hash,
    DROP COLUMN before_snapshot,
    DROP COLUMN after_snapshot,
    DROP COLUMN reason,
    MODIFY COLUMN order_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '触发本次变更的商城订单业务 ID',
    MODIFY COLUMN order_item_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '原订单明细 ID；开通或撤销分别冻结',
    MODIFY COLUMN effective_at DATETIME(3) NOT NULL COMMENT '变更后状态生效时刻，UTC 毫秒',
    MODIFY COLUMN expire_at DATETIME(3) NOT NULL COMMENT '变更后累计到期时刻，UTC 毫秒';

ALTER TABLE membership_order_fulfillment
    DROP CHECK chk_membership_fulfillment,
    DROP CHECK chk_membership_fulfillment_v1_snapshot,
    DROP INDEX uk_membership_fulfillment_quote,
    DROP COLUMN version,
    DROP COLUMN payload_hash,
    DROP COLUMN quote_id,
    DROP COLUMN policy_version,
    DROP COLUMN sku_id,
    DROP COLUMN currency,
    DROP COLUMN agreement_version,
    DROP COLUMN expected_version,
    DROP COLUMN expected_entitlement_end,
    DROP COLUMN dependency_grant_id,
    DROP COLUMN upgrade_rate_cent_per_day,
    DROP COLUMN remaining_seconds,
    DROP COLUMN quoted_at,
    DROP COLUMN latest_refund_version,
    DROP COLUMN refund_fact,
    DROP COLUMN grant_id,
    DROP COLUMN overlay_id,
    MODIFY COLUMN duration_days SMALLINT UNSIGNED NOT NULL COMMENT '成交有效期天数',
    MODIFY COLUMN status VARCHAR(20) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'PENDING_PAYMENT、PENDING、COMPLETED、FAILED、CLOSED 或 REVOKED',
    ADD CONSTRAINT chk_membership_fulfillment CHECK (
        membership_type IN ('vip','svip') AND quote_kind IN ('NEW','RENEW','UPGRADE') AND duration_days > 0
        AND status IN ('PENDING_PAYMENT','PENDING','COMPLETED','FAILED','CLOSED','REVOKED')
    );

ALTER TABLE membership_subscriptions
    DROP CHECK chk_membership_sub_status,
    DROP INDEX idx_membership_sub_next_change,
    DROP COLUMN next_change_at,
    DROP COLUMN next_segment,
    DROP COLUMN ledger_seq,
    MODIFY COLUMN status VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT 'normal' COMMENT 'normal、active 或 expired，生效仍需核验时间',
    MODIFY COLUMN effective_at DATETIME(3) NOT NULL COMMENT '当前付费周期生效 UTC 毫秒时刻',
    MODIFY COLUMN expire_at DATETIME(3) NOT NULL COMMENT '累计到期 UTC 毫秒时刻，区间左闭右开',
    ADD CONSTRAINT chk_membership_sub_status CHECK (
        (status IN ('normal','expired') AND membership_type='normal') OR (status='active' AND membership_type IN ('vip','svip'))
    );

DROP TABLE membership_subscription_refund_facts;
DROP TABLE membership_subscription_overlays;
DROP TABLE membership_subscription_grants;
DROP TABLE membership_purchase_reservations;
DROP TABLE membership_reservation_records;
DROP TABLE membership_purchase_quotes;
DROP TABLE membership_plan_versions;
DROP TABLE membership_plan_policies;
