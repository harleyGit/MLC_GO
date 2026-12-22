ALTER TABLE commerce_sim_account
    ADD COLUMN control_version BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '冻结或解冻推进的风控版本；独立于分录版本，不导致账本缺号';

CREATE TABLE commerce_sim_bank_approval (
    approval_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '独立模拟银行审批业务 ID，同时是调账分录业务键',
    operation VARCHAR(12) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'ADJUST 增量调账、POLICY 开户策略、FREEZE 卡的支出门禁',
    account_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '模拟买家账户 ID；POLICY 使用空值',
    ticket VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '同目标永久唯一的运营工单标识',
    reason VARCHAR(240) NOT NULL COMMENT '模拟调整说明，禁止保存密码、OTP、连接凭证或真实银行卡资料',
    value_minor BIGINT NOT NULL COMMENT 'ADJUST 正负增量、POLICY 初始发放分、FREEZE 固定为零',
    requested_flag BOOLEAN NOT NULL DEFAULT FALSE COMMENT 'POLICY 是否允许开户、FREEZE 是否冻结；ADJUST 固定为 0',
    expected_version BIGINT UNSIGNED NOT NULL COMMENT '申请时锁定的账本或开户策略版本',
    expected_control_version BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '申请时的买家风控版本；开户策略固定为零',
    requester_id VARBINARY(255) NOT NULL COMMENT '可信申请人用户 ID，不能审批这笔申请',
    approver_id VARBINARY(255) DEFAULT NULL COMMENT '独立审批人用户 ID，未决时为空',
    status VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT 'PENDING' COMMENT 'PENDING、APPLIED、REJECTED 或 STALE',
    ledger_tx_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL COMMENT '增量调账成功后的复式交易 ID，其余为空',
    expires_at DATETIME(3) NOT NULL COMMENT '申请期限 UTC 时间，精度毫秒，逾期只可以记录失效',
    decided_at DATETIME(3) DEFAULT NULL COMMENT '审批终态 UTC 时间，毫秒精度；未决为空',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '发起 UTC 时间，毫秒精度',
    PRIMARY KEY (approval_id),
    UNIQUE KEY uk_commerce_sim_bank_ticket (account_id,ticket),
    UNIQUE KEY uk_commerce_sim_bank_approval_ledger (ledger_tx_id),
    KEY idx_commerce_sim_bank_approval_status (status,approval_id),
    CONSTRAINT chk_commerce_sim_bank_approval CHECK (
        ((operation='ADJUST' AND account_id<>'' AND value_minor BETWEEN -5000000 AND 5000000 AND value_minor<>0 AND requested_flag=FALSE)
         OR (operation='POLICY' AND account_id='' AND value_minor BETWEEN 0 AND 5000000 AND expected_control_version=0)
         OR (operation='FREEZE' AND account_id<>'' AND value_minor=0))
        AND ((status='PENDING' AND approver_id IS NULL AND decided_at IS NULL)
         OR (status IN ('APPLIED','REJECTED','STALE') AND approver_id IS NOT NULL AND approver_id<>requester_id AND decided_at IS NOT NULL))
        AND ((operation='ADJUST' AND status='APPLIED' AND ledger_tx_id IS NOT NULL)
         OR ((operation<>'ADJUST' OR status<>'APPLIED') AND ledger_tx_id IS NULL)))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='独占虚拟银行双人审批，不允许直接设置余额';

CREATE TABLE commerce_sim_bank_audit (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '追加审计主键，用于按对象核对与归档',
    actor_id VARBINARY(255) NOT NULL COMMENT '服务器认证的查阅者、申请者或审批者',
    operation VARCHAR(24) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '受限操作类型，如读卡、读流水、申请和裁决',
    target_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '银行账户、工单或策略范围；全局列表为空',
    request_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '操作幂等标识，查询时为空',
    trace_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '服务端链路追踪 ID，缺失为空',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '访问或变更 UTC 时间，精度毫秒',
    PRIMARY KEY (id),
    KEY idx_commerce_sim_bank_audit_target (target_id,id)
) ENGINE=InnoDB COMMENT='模拟银行追加审计，禁止记录密码、OTP 或账户余额';
