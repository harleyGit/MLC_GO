-- 仅在无审批、审计或冻结变更时回退；已有财务事实时保留并前向修复。
DROP TABLE commerce_sim_bank_audit, commerce_sim_bank_approval;
ALTER TABLE commerce_sim_account DROP COLUMN control_version;
