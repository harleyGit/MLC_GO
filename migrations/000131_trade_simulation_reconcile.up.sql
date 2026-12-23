-- 在隔离部署中分批核对，以持久游标协调多实例；业务状态仍由原有权威表决定。
CREATE TABLE commerce_sim_reconcile_cursor (
    scope VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '固定扫描范围：ORDER、ACCOUNT、LEDGER、EVENT',
    after_key VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '最近完成的主键；空值从头扫描，EVENT 为十进制行号',
    swept_at DATETIME(3) DEFAULT NULL COMMENT '最近完整扫过范围的 UTC 时间，毫秒精度；NULL 表示尚未完成首轮',
    PRIMARY KEY (scope)
) ENGINE=InnoDB COMMENT='独占模拟交易的有界对账续作位置，不存储资金或身份凭证';

INSERT INTO commerce_sim_reconcile_cursor(scope) VALUES ('ORDER'),('ACCOUNT'),('LEDGER'),('EVENT');

CREATE TABLE commerce_sim_reconcile_case (
    scope VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '对账范围，与扫描游标范围一致',
    subject_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '权威订单、账户、账本交易或 Outbox 内部行号，无个人信息',
    reason_code VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '稳定异常原因，例如 ESCROW_BALANCE 或 INBOX_LAG',
    account_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '异常涉及的资金账户，未知或非资金异常为空',
    peer_account_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '复式交易的另一账户，没有时为空',
    is_open BOOLEAN NOT NULL DEFAULT TRUE COMMENT '1 未核验恢复，应按范围阻止相关资金操作；0 主库再核验已经一致',
    first_seen_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '首次观测到该问题的 UTC 时间，毫秒精度',
    last_seen_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '最近观测到该问题的 UTC 时间，毫秒精度',
    resolved_at DATETIME(3) DEFAULT NULL COMMENT '主库核验恢复的 UTC 时间，毫秒精度；工单待查时为空',
    PRIMARY KEY (scope,subject_id),
    KEY idx_commerce_sim_case_active (is_open,scope,subject_id),
    KEY idx_commerce_sim_case_account (account_id,is_open),
    KEY idx_commerce_sim_case_peer (peer_account_id,is_open)
) ENGINE=InnoDB COMMENT='只记录异常及恢复证据，不自动改写权威账本、订单或库存';

-- 单订单成功售后至多十笔；索引隔离历史拒绝及撤回申请，使拨款校验保持有界。
ALTER TABLE commerce_sim_after_sale ADD KEY idx_commerce_sim_sale_order_result (order_id,status,after_sale_id);
