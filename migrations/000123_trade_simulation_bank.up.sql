-- 模拟金额全部为有符号整数分；仅发行科目允许为负，不连接 M 币或真实支付账户。
CREATE TABLE commerce_sim_account (
    account_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '模拟账户业务 ID，用于固定账户锁序',
    account_kind VARCHAR(12) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'BUYER 买家、ESCROW 单订单担保、SHOP 店铺、ISSUANCE 发行科目',
    owner_key VARBINARY(255) NOT NULL COMMENT '类型内唯一归属：用户、订单、店铺业务 ID 或发行分片',
    balance_minor BIGINT NOT NULL DEFAULT 0 COMMENT '可用模拟人民币分，除发行科目不得为负数',
    version BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '每一条不可变分录推进一版，0 表示没有账本分录',
    frozen BOOLEAN NOT NULL DEFAULT FALSE COMMENT '1 停止支出，原路退款仍允许入账；发行科目不冻结',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '开户 UTC 时间，精度毫秒',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '最近余额变动或冻结 UTC 时间，精度毫秒',
    PRIMARY KEY (account_id),
    UNIQUE KEY uk_commerce_sim_account_owner (account_kind,owner_key),
    CONSTRAINT chk_commerce_sim_account CHECK (
        account_kind IN ('BUYER','ESCROW','SHOP','ISSUANCE') AND (account_kind='ISSUANCE' OR balance_minor>=0)
        AND frozen IN (0,1) AND (account_kind='BUYER' OR frozen=0)
    )
) ENGINE=InnoDB COMMENT='隔离模拟人民币账户；无信用透支或真实资产映射';

CREATE TABLE commerce_sim_bank_policy (
    id TINYINT UNSIGNED NOT NULL COMMENT '初始化策略当前指针，固定编号 1',
    version BIGINT UNSIGNED NOT NULL COMMENT '生效策略版本，正整数；旧卡保留原发放版本',
    initial_minor BIGINT NOT NULL COMMENT '首次开卡发放模拟人民币分，可以为 0',
    enabled BOOLEAN NOT NULL COMMENT '是否允许新卡开户，已有账户和退款不受影响',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '生效 UTC 时间，精度毫秒',
    PRIMARY KEY (id),
    CONSTRAINT chk_commerce_sim_bank_policy CHECK (id=1 AND version>0 AND initial_minor>=0 AND enabled IN (0,1))
) ENGINE=InnoDB COMMENT='模拟银行开户策略只影响未激活用户';

INSERT INTO commerce_sim_bank_policy(id,version,initial_minor,enabled) VALUES (1,1,5000000,TRUE);

CREATE TABLE commerce_sim_card (
    card_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '平台生成的模拟卡业务标识，无真实银行卡号',
    user_id VARCHAR(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci NOT NULL COMMENT '已存在的用户标识，每用户最多一张模拟卡',
    account_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '唯一关联买家模拟账户',
    last4 CHAR(4) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '随机四位展示尾号，无支付或身份授权作用',
    policy_version BIGINT UNSIGNED NOT NULL COMMENT '发放时使用的初始化策略版本，重复开卡不重新计算',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '首次激活 UTC 时间，精度毫秒',
    PRIMARY KEY (card_id),
    UNIQUE KEY uk_commerce_sim_card_user (user_id),
    UNIQUE KEY uk_commerce_sim_card_account (account_id),
    KEY idx_commerce_sim_card_last4 (last4,card_id),
    CONSTRAINT fk_commerce_sim_card_user FOREIGN KEY (user_id) REFERENCES users(user_id) ON DELETE RESTRICT,
    CONSTRAINT fk_commerce_sim_card_account FOREIGN KEY (account_id) REFERENCES commerce_sim_account(account_id) ON DELETE RESTRICT
) ENGINE=InnoDB COMMENT='模拟银行卡，一人一卡；禁止删号产生未归属资金';

CREATE TABLE commerce_sim_ledger_tx (
    ledger_tx_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '复式入账交易标识',
    biz_type VARCHAR(24) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '业务类型：初始化、支付、退款、结算或已审批调整',
    biz_id VARBINARY(255) NOT NULL COMMENT '业务唯一键，例如首次发放的用户 ID 或权威支付 ID',
    debit_account_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '扣减账户业务 ID',
    credit_account_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '增加账户业务 ID',
    amount_minor BIGINT NOT NULL COMMENT '转移的正整数模拟人民币分，退款记录独立业务 ID',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '与分录及账户同事务提交的 UTC 时间，精度毫秒',
    PRIMARY KEY (ledger_tx_id),
    UNIQUE KEY uk_commerce_sim_ledger_biz (biz_type,biz_id),
    CONSTRAINT chk_commerce_sim_ledger_tx CHECK (amount_minor>0 AND debit_account_id<>credit_account_id)
) ENGINE=InnoDB COMMENT='不可变复式交易头，只允许新增';

CREATE TABLE commerce_sim_ledger_entry (
    ledger_tx_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '复式账本交易 ID',
    line_no TINYINT UNSIGNED NOT NULL COMMENT '1 为负数扣减、2 为正数增加，必须成对提交',
    account_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '该分录所属模拟账户',
    account_version BIGINT UNSIGNED NOT NULL COMMENT '写入分录时推进的账户版本，用于核对余额链',
    delta_minor BIGINT NOT NULL COMMENT '该账户变动量，模拟人民币分；同交易两条符号相反',
    balance_after_minor BIGINT NOT NULL COMMENT '账户变动后模拟人民币分，仅发行科目可为负',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '入账 UTC 时间，精度毫秒',
    PRIMARY KEY (ledger_tx_id,line_no),
    UNIQUE KEY uk_commerce_sim_ledger_account_version (account_id,account_version),
    CONSTRAINT chk_commerce_sim_entry CHECK (account_version>0 AND ((line_no=1 AND delta_minor<0) OR (line_no=2 AND delta_minor>0)))
) ENGINE=InnoDB COMMENT='按交易原子追加的两条分录；账户流水按版本精确续页';
