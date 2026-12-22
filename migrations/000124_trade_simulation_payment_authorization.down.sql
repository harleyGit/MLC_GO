-- 不能删除消耗过的挑战和尝试结果，否则未知提交无法按原 ID 确认。
SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = '禁止删除付款授权和尝试事实；关闭新交易后前向修复';
