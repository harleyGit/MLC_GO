-- 仅在隔离库、切换用户内序号前回退。已写入新事实时保留扩展及索引，回退应用版本。
CREATE TEMPORARY TABLE hg_membership_seq_guard (
    blocked TINYINT NOT NULL COMMENT '存在用户内序号时阻止删除唯一约束',
    CHECK (blocked = 0)
);
INSERT INTO hg_membership_seq_guard (blocked)
SELECT EXISTS(SELECT 1 FROM membership_exp_ledgers WHERE seq IS NOT NULL LIMIT 1);
DROP TEMPORARY TABLE hg_membership_seq_guard;

ALTER TABLE membership_order_fulfillment
    DROP KEY idx_membership_fulfillment_retry_user,
    ALGORITHM=INPLACE, LOCK=NONE;
ALTER TABLE membership_exp_ledgers
    DROP KEY idx_membership_exp_user_time,
    DROP KEY uk_membership_exp_user_seq,
    ALGORITHM=INPLACE, LOCK=NONE;
