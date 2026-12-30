-- 回退仅移除周期进度字段，签到奖励流水与每日计数继续保留。
ALTER TABLE membership_daily_counters
    DROP COLUMN checkin_cycle_days,
    ALGORITHM=INSTANT;
