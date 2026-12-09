-- 仅排空回收任务并确认放弃头像归属记录后，才可人工执行此回退。
DROP TABLE user_avatar_uploads;
DROP TABLE media_removal_jobs;
