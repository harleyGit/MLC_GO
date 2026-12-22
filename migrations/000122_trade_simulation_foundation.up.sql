-- 仅增加虚拟卡模式和独立扩展表。旧模式的状态域、订单、库存和幂等唯一键保持原样。
ALTER TABLE commerce_order
    DROP CHECK chk_commerce_order_status,
    ADD CONSTRAINT chk_commerce_order_status CHECK (
        (checkout_mode=0 AND status BETWEEN 1 AND 6)
        OR (checkout_mode=1 AND status BETWEEN 1 AND 8)
        OR (checkout_mode=2 AND status IN (1,2,3,4,5,6))
    ),
    ADD KEY idx_commerce_buyer_mode_cursor (user_id,checkout_mode,id),
    ADD KEY idx_commerce_shop_mode_cursor (merchant_id,checkout_mode,id);

-- 不自动注册任何数据库；独占环境的运维凭据显式登记后，才允许服务装配模拟能力。
CREATE TABLE commerce_sim_deployment (
    id TINYINT UNSIGNED NOT NULL COMMENT '隔离登记单例，只允许编号 1',
    deployment_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '独占部署标识，必须与进程显式声明一致',
    environment VARCHAR(8) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '阶段标识，debug、pre 或 prod；用于拒绝跨阶段挂载',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '由隔离环境运维登记的 UTC 时间，精度毫秒',
    PRIMARY KEY (id),
    CONSTRAINT chk_commerce_sim_deployment CHECK (id=1 AND environment IN ('debug','pre','prod'))
) ENGINE=InnoDB COMMENT='虚拟卡交易独占部署证明；普通数据库保持空表';

CREATE TABLE commerce_sim_quote (
    quote_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '一次性报价业务 ID，创建后只允许一次成交',
    buyer_id VARBINARY(255) NOT NULL COMMENT '报价所属用户业务 ID，按字节精确比较',
    product_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '已审核实物商品业务 ID',
    sku_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '固定的销售 SKU ID',
    address_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '本人地址簿的业务 ID，不包含地址明文',
    address_revision BINARY(32) NOT NULL COMMENT '地址规范化快照的带密钥摘要，用于比对报价后发生的地址变动',
    quantity TINYINT UNSIGNED NOT NULL COMMENT '购买数量，1 至 10 件',
    product_version BIGINT UNSIGNED NOT NULL COMMENT '报价时公开商品内容版本，不随草稿变化',
    price_version BIGINT UNSIGNED NOT NULL COMMENT '当前即时报价版本，无单独报价时为 0',
    amount_minor BIGINT NOT NULL COMMENT '权威应付模拟人民币分，必须为正',
    expires_at DATETIME(3) NOT NULL COMMENT '报价截止 UTC 时间，精度毫秒',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '数据库签发报价 UTC 时间，精度毫秒',
    PRIMARY KEY (quote_id),
    KEY idx_commerce_sim_quote_expiry (expires_at,quote_id),
    CONSTRAINT chk_commerce_sim_quote_money CHECK (quantity BETWEEN 1 AND 10 AND amount_minor>0 AND product_version>0)
) ENGINE=InnoDB COMMENT='仅绑定报价参数，报价不消耗库存';

CREATE TABLE commerce_sim_order (
    order_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '同时关联 trade_order 和 checkout_mode=2 的 commerce_order',
    quote_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '已消费的一次性报价，按订单永久去重',
    payment_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '每笔订单唯一绑定的虚拟卡 payment_order 支付 ID',
    address_box VARBINARY(8192) NOT NULL COMMENT '冻结的收件人与备注加密快照，包含版本及认证数据',
    state VARCHAR(24) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '独立主状态：PENDING_PAYMENT、PAID、SHIPPING、DELIVERED、COMPLETED、CLOSED、REFUNDED',
    version BIGINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '每次权威变更递增，阻止旧命令或投影回退',
    close_reason VARCHAR(24) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '关闭原因，未关闭为空；系统与用户取消分别记录',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '建单 UTC 时间，精度毫秒',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '最近变动 UTC 时间，精度毫秒',
    PRIMARY KEY (order_id),
    UNIQUE KEY uk_commerce_sim_order_quote (quote_id),
    UNIQUE KEY uk_commerce_sim_order_payment (payment_id),
    CONSTRAINT chk_commerce_sim_order_state CHECK (
        version>0 AND state IN ('PENDING_PAYMENT','PAID','SHIPPING','DELIVERED','COMPLETED','CLOSED','REFUNDED')
    )
) ENGINE=InnoDB COMMENT='隔离虚拟卡订单只补齐统一交易表缺少的版本及加密快照';

CREATE TABLE commerce_sim_command (
    actor_id VARBINARY(255) NOT NULL COMMENT '可信 JWT 用户或内部服务业务 ID，按字节精确比较',
    operation VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '服务端定义的命令类型作用域',
    request_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '同主体同操作内的客户端或任务稳定请求标识',
    request_hash BINARY(32) NOT NULL COMMENT '规范化非敏感请求摘要，禁止纳入 PIN 与授权凭证',
    resource_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '首次提交的权威结果业务 ID，原样重放返回同一资源',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '与业务事实同事务提交的 UTC 时间，精度毫秒',
    PRIMARY KEY (actor_id,operation,request_id)
) ENGINE=InnoDB COMMENT='模拟资金和履约命令去重事实；永久业务唯一键避免过期重入';

CREATE TABLE commerce_sim_state_log (
    order_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '订单业务 ID',
    version BIGINT UNSIGNED NOT NULL COMMENT '提交后的订单版本，单订单每版本一条审计',
    action_code VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '服务端领域动作，不接受客户指定动作结果',
    actor_id VARBINARY(255) NOT NULL COMMENT '可信用户或内部任务业务 ID',
    request_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '命令去重和链路审计用请求标识',
    trace_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '本次链路标识，无追踪时为空',
    from_state VARCHAR(24) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '变更前主状态，首次建单为空',
    to_state VARCHAR(24) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '变更后主状态，跨领域动作可保持主状态',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '审计提交 UTC 时间，精度毫秒',
    PRIMARY KEY (order_id,version)
) ENGINE=InnoDB COMMENT='订单与同事务事件对应的追加审计';

CREATE TABLE commerce_sim_inbox (
    consumer VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '稳定的模拟投影消费者逻辑名称',
    event_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '既有事件信封的 eventId，与消费者组成唯一键',
    processed_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '消费效果持久化 UTC 时间，精度毫秒',
    PRIMARY KEY (consumer,event_id)
) ENGINE=InnoDB COMMENT='模拟交易消费幂等，Inbox 与投影同事务提交';
