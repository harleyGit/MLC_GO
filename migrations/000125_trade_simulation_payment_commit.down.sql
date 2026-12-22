-- 已承诺的履约须继续可追溯，通过前向变更修复。
SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = '禁止删除已支付订单的履约事实';
