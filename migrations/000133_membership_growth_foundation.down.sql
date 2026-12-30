-- 仅用于没有会员写入的隔离验收或经备份确认的数据回退。
DROP TABLE membership_event_inbox;
DROP TABLE membership_daily_counters;
DROP TABLE membership_exp_ledgers;
DROP TABLE membership_user_profiles;
DROP TABLE membership_growth_rules;
DROP TABLE membership_level_current;
DROP TABLE membership_level_configs;
