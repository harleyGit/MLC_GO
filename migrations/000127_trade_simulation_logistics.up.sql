ALTER TABLE commerce_sim_fulfillment
    ADD COLUMN active_shipment_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '当前有效单包裹 ID，空表示尚无运单；撤销后旧包裹保留',
    ADD COLUMN refund_blocked BOOLEAN NOT NULL DEFAULT FALSE COMMENT '售后门禁，开启后暂停打包、预约、手工录单及确认收货',
    ADD KEY idx_commerce_sim_active_shop (merchant_id,order_id);

CREATE TABLE commerce_sim_pickup_point (
    merchant_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '有效模拟店铺 ID，首期每店一个取件点',
    point_label VARCHAR(100) NOT NULL COMMENT '取件点展示名称，仅限模拟仓库标识，不保存真实联系人或街道地址',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '店主最近维护的 UTC 时间，毫秒精度',
    PRIMARY KEY (merchant_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='模拟物流店铺自定义的取件点，仅用于预约快照';

CREATE TABLE commerce_sim_shipment (
    shipment_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '当前单包裹的独立代际 ID；取消重约必须生成新 ID',
    order_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '所属虚拟卡订单，先锁同一权威订单再修改包裹',
    carrier_code VARCHAR(24) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '阶段一 MLC_DEMO 或 MLC_MANUAL，二者的物流事实均仅为模拟',
    waybill_no VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL COMMENT '承运商范围内永久唯一的模拟运单号；预约确认前为空',
    pickup_point VARCHAR(100) NOT NULL DEFAULT '' COMMENT '预约时冻结的模拟取件点名称；手工录单为空',
    window_start DATETIME(3) DEFAULT NULL COMMENT '预约窗口开始 UTC 时间，毫秒精度；手工录单为空',
    window_end DATETIME(3) DEFAULT NULL COMMENT '预约窗口结束 UTC 时间，毫秒精度；手工录单为空',
    pickup_status VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'NONE、REQUESTED、CONFIRMED、FAILED 或 CANCELLED',
    pickup_retry_at DATETIME(3) DEFAULT NULL COMMENT '可处理时间或租约截止 UTC 毫秒；预约结束后为空',
    pickup_lease BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '预约工作者认领代次，过期结果不得更新新代次',
    failure_code VARCHAR(24) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT 'WINDOW_EXPIRED、PROVIDER_UNAVAILABLE 或 AFTER_SALE；无失败为空',
    stage TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0未揽收、1已揽收、2运输、3派送、4签收；作废包裹以当前指针判定',
    accepted_at DATETIME(3) DEFAULT NULL COMMENT '首个有效揽收的 UTC 业务时间，毫秒精度；未揽收为空',
    last_occurred_at DATETIME(3) DEFAULT NULL COMMENT '最近一次推进状态的 UTC 业务时间，毫秒精度；无轨迹为空',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '包裹创建 UTC 时间，毫秒精度',
    updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3) COMMENT '包裹更新 UTC 时间，毫秒精度',
    PRIMARY KEY (shipment_id),
    UNIQUE KEY uk_commerce_sim_waybill (carrier_code,waybill_no),
    KEY idx_commerce_sim_shipment_order (order_id,created_at,shipment_id),
    KEY idx_commerce_sim_pickup_due (pickup_status,pickup_retry_at,shipment_id),
    CONSTRAINT chk_commerce_sim_shipment CHECK (stage<=4 AND carrier_code IN ('MLC_DEMO','MLC_MANUAL')
        AND pickup_status IN ('NONE','REQUESTED','CONFIRMED','FAILED','CANCELLED')
        AND ((stage=0 AND accepted_at IS NULL AND last_occurred_at IS NULL)
          OR (stage>0 AND accepted_at IS NOT NULL AND last_occurred_at>=accepted_at)))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='模拟单包裹、预约及永久运单号登记，旧代次不能推进现单';

CREATE TABLE commerce_sim_tracking (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '同一发生毫秒的稳定游标，不直接暴露给客户端',
    shipment_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '签名请求绑定的运单历史代际 ID',
    event_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '承运商稳定事件 ID，同包裹重放必须同内容',
    stage TINYINT UNSIGNED NOT NULL COMMENT '1已揽收、2运输、3派送、4签收',
    occurred_at DATETIME(3) NOT NULL COMMENT '可信来源报告的 UTC 业务发生时间，毫秒精度',
    received_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '服务端收到 UTC 时间，毫秒精度',
    actor_id VARBINARY(255) NOT NULL COMMENT '可信渠道或已授权模拟操作者，轨迹查询不返回此列',
    request_hash BINARY(32) NOT NULL COMMENT '同事件规范内容摘要，不存签名、日志正文或运单原始载荷',
    inactive BOOLEAN NOT NULL DEFAULT FALSE COMMENT '为旧代次或已撤销包裹补记，不能推进任何当前状态',
    PRIMARY KEY (id),
    UNIQUE KEY uk_commerce_sim_tracking_event (shipment_id,event_id),
    KEY idx_commerce_sim_tracking_page (shipment_id,occurred_at,id),
    KEY idx_commerce_sim_tracking_stage (shipment_id,stage,occurred_at,id),
    CONSTRAINT chk_commerce_sim_tracking_stage CHECK (stage BETWEEN 1 AND 4)
) ENGINE=InnoDB COMMENT='去重后的可信模拟物流时间线；首期只接收枚举状态，不收集地点或原始个人信息';

CREATE TABLE commerce_sim_receiver_access (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '收货快照每次授权解封的审计编号',
    order_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '查阅的模拟订单 ID，不保存快照内容',
    merchant_id VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '授权读取的活动店铺 ID',
    actor_id VARBINARY(255) NOT NULL COMMENT '被核实的登录店主 ID',
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '授权读取的 UTC 时间，毫秒精度',
    PRIMARY KEY (id),
    KEY idx_commerce_sim_receiver_order (order_id,id)
) ENGINE=InnoDB COMMENT='店主限履约期解封收货信息的追加审计';
