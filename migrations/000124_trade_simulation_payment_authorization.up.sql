CREATE TABLE commerce_sim_pin (
    user_id VARCHAR(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci NOT NULL COMMENT '虚拟卡所有人，一人一份独立模拟 PIN 凭证',
    salt BINARY(16) NOT NULL COMMENT '服务端随机盐，按每次设密或重置独立生成',
    pin_hash BINARY(32) NOT NULL COMMENT '带盐及独立 pepper 的 Argon2id 结果，不保存 PIN 或可直接使用的凭证',
    pepper_version SMALLINT UNSIGNED NOT NULL COMMENT '部署所用 pepper 和 Argon2id 参数档案版本，当前为 1',
    version BIGINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '每次重置推进凭证版本，所有旧支付挑战随即失效',
    failed_count TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '已持久化的连续失败次数，达到 5 时阻断',
    locked_until DATETIME(3) DEFAULT NULL COMMENT '失败锁定截止 UTC 时间，精度毫秒，空表示未锁',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '最近修改或失败计数变动 UTC 时间，精度毫秒',
    PRIMARY KEY (user_id),
    CONSTRAINT fk_commerce_sim_pin_card FOREIGN KEY (user_id) REFERENCES commerce_sim_card(user_id) ON DELETE RESTRICT,
    CONSTRAINT chk_commerce_sim_pin CHECK (version>0 AND pepper_version>0 AND failed_count<=5)
) ENGINE=InnoDB COMMENT='虚拟银行独立 PIN 凭证，登录密码及 MFA 继续由 IAM 管理';

CREATE TABLE commerce_sim_payment_challenge (
    challenge_id CHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '服务端生成的 32 字节随机挑战 ID，以十六进制传输',
    payment_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '绑定的虚拟卡支付业务 ID',
    user_id VARBINARY(255) NOT NULL COMMENT '挑战所属买家 ID，按字节精确比较',
    session_digest BINARY(32) NOT NULL COMMENT '当前验证过的登录会话 ID 摘要，不保存令牌',
    card_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '绑给本次授权的模拟卡 ID',
    amount_minor BIGINT NOT NULL COMMENT '绑定的支付模拟人民币分，必须为正',
    currency CHAR(3) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '绑定模拟人民币 CNY',
    order_version BIGINT UNSIGNED NOT NULL COMMENT '授权时冻结的订单版本',
    pin_version BIGINT UNSIGNED NOT NULL COMMENT '授权时冻结的 PIN 凭证版本',
    expires_at DATETIME(3) NOT NULL COMMENT 'UTC 毫秒，挑战最迟在支付截止时失效',
    used_at DATETIME(3) DEFAULT NULL COMMENT '首次消费 UTC 时间，空表示未消费',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '签发 UTC 时间，精度毫秒',
    PRIMARY KEY (challenge_id),
    KEY idx_commerce_sim_challenge_payment (payment_id,expires_at),
    KEY idx_commerce_sim_challenge_expiry (expires_at,challenge_id),
    CONSTRAINT chk_commerce_sim_challenge CHECK (amount_minor>0 AND currency='CNY' AND order_version>0 AND pin_version>0)
) ENGINE=InnoDB COMMENT='挑战只绑定一次付款授权，不保存 PIN';

CREATE TABLE commerce_sim_payment_attempt (
    payment_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '虚拟卡支付权威业务 ID',
    attempt_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '客户端同次确认的稳定幂等标识',
    challenge_id CHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '该尝试消费的挑战 ID，每挑战至多一个尝试',
    user_id VARBINARY(255) NOT NULL COMMENT '付款人业务 ID，查询按字节限制归属',
    card_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '该尝试固定的卡 ID',
    result_code INT NOT NULL COMMENT '200 表示已提交成功，其它为稳定的拒绝业务码',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '结果持久化 UTC 时间，精度毫秒',
    PRIMARY KEY (payment_id,attempt_id),
    UNIQUE KEY uk_commerce_sim_attempt_challenge (challenge_id)
) ENGINE=InnoDB COMMENT='本人可查询的付款尝试结果；不存 PIN 或请求摘要';
