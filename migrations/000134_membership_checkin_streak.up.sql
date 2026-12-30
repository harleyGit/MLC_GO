-- 在既有签到事实中记录周期进度，历史数据按用户首次查询或签到时有界读取。
ALTER TABLE membership_daily_counters
    ADD COLUMN checkin_cycle_days TINYINT UNSIGNED NULL DEFAULT NULL COMMENT '每日签到完成后的周期天数，1至7，7表示周期已完成；NULL表示历史签到或其他规则',
    ALGORITHM=INSTANT;
