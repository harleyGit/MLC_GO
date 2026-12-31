-- 只扩展静态配置。旧规则有各自的有效起点，旧等级只有当前指针，历史生效时间不可推定。
ALTER TABLE membership_config_releases
    DROP CHECK chk_membership_release_state,
    MODIFY COLUMN effective_at DATETIME(3) NULL COMMENT '版本有效起点，UTC 毫秒，含该时刻；仅历史等级快照未知时为空',
    ADD CONSTRAINT chk_membership_release_state CHECK (
        (status='legacy' AND config_type IN ('level','growth_rule') AND (effective_at IS NOT NULL OR config_type='level')
            AND approval_id IS NULL AND approver IS NULL AND published_at IS NULL AND disabled_at IS NULL)
        OR (effective_at IS NOT NULL AND (
            (status IN ('draft','in_review','approved','rejected') AND published_at IS NULL AND disabled_at IS NULL)
            OR (status='published' AND published_at IS NOT NULL AND disabled_at IS NULL)
            OR (status='disabled' AND published_at IS NOT NULL AND disabled_at IS NOT NULL AND disabled_at >= published_at)
        ))
    );

-- 规则以编码、等级以数字排序，使用 MySQL 规范化 JSON 数组逐行计算摘要，保留 NULL 与空值的区别。
-- 只聚合小型配置表。逐行摘要为固定 64 字节，截断时整体摘要为空，拒绝写入错误的快照。
SET @hg_membership_previous_concat_len = @@SESSION.group_concat_max_len;
SET SESSION group_concat_max_len = 1048576;
START TRANSACTION;
INSERT INTO membership_config_releases (release_id,config_type,version,status,effective_at,author,checksum)
SELECT CONCAT('membership-level-legacy-',hg_seed.config_version),'level',hg_seed.config_version,'legacy',
       hg_seed.effective_at,'migration-000141',UNHEX(SHA2(hg_seed.digests,256))
FROM (
    SELECT config_version,MIN(effective_at) AS effective_at,
           GROUP_CONCAT(SHA2(CAST(JSON_ARRAY(config_version,level,level_name,minimum_experience,code,effective_at)
               AS CHAR CHARACTER SET utf8mb4),256) ORDER BY level SEPARATOR '') AS digests
    FROM membership_level_configs GROUP BY config_version
    HAVING COUNT(*)=7 AND (COUNT(effective_at)=0 OR (COUNT(effective_at)=7 AND MIN(effective_at)=MAX(effective_at)))
) hg_seed
LEFT JOIN membership_config_releases hg_release ON hg_release.config_type='level' AND hg_release.version=hg_seed.config_version
WHERE hg_release.release_id IS NULL;

-- 旧规则版本号按编码独立递增。兼容包起点仅记录最早规则的起点，选取仍按每条规则的实际窗口。
INSERT INTO membership_config_releases (release_id,config_type,version,status,effective_at,author,checksum)
SELECT CONCAT('membership-growth-legacy-',hg_seed.rule_version),'growth_rule',hg_seed.rule_version,'legacy',
       hg_seed.effective_at,'migration-000141',UNHEX(SHA2(IF(OCTET_LENGTH(hg_seed.digests)=hg_seed.rule_count*64,hg_seed.digests,NULL),256))
FROM (
    SELECT rule_version,MIN(effective_at) AS effective_at,COUNT(*) AS rule_count,
           GROUP_CONCAT(SHA2(CAST(JSON_ARRAY(rule_code,rule_version,rule_name,reward_exp,spend_step_cent,period_type,
               max_daily_count,max_daily_exp,enabled,effective_at,end_at,event_type,source_type,formula_type,dedup_policy,policy_json)
               AS CHAR CHARACTER SET utf8mb4),256) ORDER BY rule_code SEPARATOR '') AS digests
    FROM membership_growth_rules GROUP BY rule_version
) hg_seed
LEFT JOIN membership_config_releases hg_release ON hg_release.config_type='growth_rule' AND hg_release.version=hg_seed.rule_version
WHERE hg_release.release_id IS NULL;
COMMIT;
SET SESSION group_concat_max_len = @hg_membership_previous_concat_len;
SET @hg_membership_previous_concat_len = NULL;

-- 兼容快照只允许由上面的迁移生成，后续运营必须从真实审批流程产生新版本。
CREATE TRIGGER hg_membership_legacy_release_insert BEFORE INSERT ON membership_config_releases FOR EACH ROW
BEGIN
    IF NEW.status='legacy' THEN
        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='会员兼容快照只能由迁移建立';
    END IF;
END;
CREATE TRIGGER hg_membership_legacy_release_update BEFORE UPDATE ON membership_config_releases FOR EACH ROW
BEGIN
    IF OLD.status='legacy' OR NEW.status='legacy' THEN
        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='会员兼容快照不可修改';
    END IF;
END;
CREATE TRIGGER hg_membership_legacy_release_delete BEFORE DELETE ON membership_config_releases FOR EACH ROW
BEGIN
    IF OLD.status='legacy' THEN
        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='会员兼容快照须保留';
    END IF;
END;

-- 已进入执行表的配置是冻结内容。运营使用新版本，不能改写旧门槛、奖励、额度或截止时间。
CREATE TRIGGER hg_membership_level_config_update BEFORE UPDATE ON membership_level_configs FOR EACH ROW
    SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='会员等级版本不可修改';
CREATE TRIGGER hg_membership_level_config_delete BEFORE DELETE ON membership_level_configs FOR EACH ROW
    SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='会员等级版本须保留';
CREATE TRIGGER hg_membership_rule_config_update BEFORE UPDATE ON membership_growth_rules FOR EACH ROW
BEGIN
    -- 兼容旧停用规则种子 ON DUPLICATE KEY UPDATE 的等值重放。
    IF NEW.rule_code<>OLD.rule_code OR NEW.rule_version<>OLD.rule_version OR BINARY NEW.rule_name<>BINARY OLD.rule_name
        OR NEW.reward_exp<>OLD.reward_exp OR NEW.spend_step_cent<>OLD.spend_step_cent OR NEW.period_type<>OLD.period_type
        OR NEW.max_daily_count<>OLD.max_daily_count OR NEW.max_daily_exp<>OLD.max_daily_exp OR NEW.enabled<>OLD.enabled
        OR NEW.effective_at<>OLD.effective_at OR NOT (NEW.end_at<=>OLD.end_at) OR NOT (NEW.event_type<=>OLD.event_type)
        OR NOT (NEW.source_type<=>OLD.source_type) OR NOT (NEW.formula_type<=>OLD.formula_type)
        OR NOT (NEW.dedup_policy<=>OLD.dedup_policy) OR NOT (NEW.policy_json<=>OLD.policy_json) THEN
        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='会员成长规则版本不可修改';
    END IF;
END;
CREATE TRIGGER hg_membership_rule_config_delete BEFORE DELETE ON membership_growth_rules FOR EACH ROW
    SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='会员成长规则版本须保留';
