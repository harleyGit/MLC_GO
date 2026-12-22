-- 模拟交易新增运维字典；保留既有编号、消息、HTTP 状态和旧客户端协商。
INSERT INTO hg_error_code_catalog (code,error_key,module,submodule,http_status,default_message,retryable) VALUES
(1403005,'MALL_QUOTE_EXPIRED','MALL',3,409,'报价已过期，请重新确认订单',false),
(1403006,'MALL_QUOTE_CHANGED','MALL',3,409,'商品价格或地址已变化，请核对最新报价',false),
(1403007,'MALL_ORDER_NOT_DELIVERED','MALL',3,409,'订单尚未可信签收',false),
(1403008,'MALL_AFTER_SALE_BLOCKED','MALL',3,409,'售后处理期间暂不可执行此操作',false),
(1503004,'PAYMENT_PIN_REQUIRED','PAYMENT',3,409,'请先设置独立的模拟支付密码',false),
(1503005,'PAYMENT_PIN_INVALID','PAYMENT',3,403,'模拟支付密码错误',false),
(1503006,'PAYMENT_PIN_LOCKED','PAYMENT',3,429,'尝试次数过多，请稍后再试',true),
(1503007,'PAYMENT_CHALLENGE_INVALID','PAYMENT',3,409,'支付授权已失效，请重新核对收银台',false),
(1503008,'PAYMENT_BALANCE_INSUFFICIENT','PAYMENT',3,409,'模拟银行卡可用余额不足',false),
(1503009,'PAYMENT_CARD_FROZEN','PAYMENT',3,409,'模拟银行卡已冻结',false);
