-- 余额、首次发放唯一性和分录必须可复核；暂停新写入并向前修复。
SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = '禁止回退删除模拟账户和复式账本';
