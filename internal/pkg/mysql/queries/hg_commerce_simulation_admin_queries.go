package SQLQueriesPackage

const (
	// 变更要求当前全局超管和另外授予的操作权限；不从默认超管角色自动授予模拟资产权限。
	HGSimBankSuperAdminSQL = `SELECT 1 FROM iam_user_role_bindings b JOIN iam_roles r ON r.id=b.role_id AND r.role_code='super_admin' AND r.status=1
		WHERE b.user_id=? AND b.status=1 AND b.scope_type='global' AND b.scope_id=''
		AND (b.expires_at IS NULL OR b.expires_at>UTC_TIMESTAMP(3)) LIMIT 1`
	HGSimBankSuperAdminLockSQL  = HGSimBankSuperAdminSQL + ` FOR SHARE`
	HGSimBankActiveAdminLockSQL = HGSelectIAMManager + ` FOR SHARE`
	HGSimBankPermissionLockSQL  = HGSelectIAMPermission + ` FOR SHARE`
	HGSimBankPolicyLockSQL      = `SELECT version,initial_minor,enabled FROM commerce_sim_bank_policy WHERE id=1 FOR UPDATE`
	HGSimBankPolicyUpdateSQL    = `UPDATE commerce_sim_bank_policy SET initial_minor=?,enabled=?,version=version+1 WHERE id=1 AND version=?`
	HGSimBankFreezeSQL          = `UPDATE commerce_sim_account SET frozen=?,control_version=control_version+1
		WHERE account_id=? AND account_kind='BUYER' AND version=? AND control_version=?`
	HGSimBankAuditSQL          = `INSERT INTO commerce_sim_bank_audit(actor_id,operation,target_id,request_id,trace_id) VALUES (?,?,?,?,?)`
	HGSimBankApprovalInsertSQL = `INSERT INTO commerce_sim_bank_approval(approval_id,operation,account_id,ticket,reason,value_minor,
		requested_flag,expected_version,expected_control_version,requester_id,expires_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,UTC_TIMESTAMP(3)+INTERVAL 24 HOUR)`
	hgSimBankApprovalColumns = `approval_id,operation,account_id,ticket,reason,value_minor,requested_flag,expected_version,expected_control_version,
		requester_id,COALESCE(approver_id,''),status,expires_at,decided_at,created_at,UTC_TIMESTAMP(3)`
	HGSimBankApprovalReadSQL = `SELECT ` + hgSimBankApprovalColumns + ` FROM commerce_sim_bank_approval WHERE approval_id=?`
	HGSimBankApprovalLockSQL = HGSimBankApprovalReadSQL + ` FOR UPDATE`
	// 审批列表按状态和业务 ID 索引顺序读取，仅返回 51 条，无全局计数。
	HGSimBankApprovalsSQL = `SELECT ` + hgSimBankApprovalColumns + ` FROM commerce_sim_bank_approval FORCE INDEX (idx_commerce_sim_bank_approval_status)
		WHERE status=? AND approval_id<? ORDER BY approval_id DESC LIMIT 51`
	HGSimBankApprovalDecideSQL = `UPDATE commerce_sim_bank_approval SET approver_id=?,status=?,ledger_tx_id=?,decided_at=UTC_TIMESTAMP(3)
		WHERE approval_id=? AND status='PENDING'`
	// 审批回查只用于通知；账户接收人由已入账的目标卡行索引确定。
	HGSimBankNoticeSourceSQL = `SELECT a.requester_id,COALESCE(CASE WHEN a.status='APPLIED' THEN c.user_id END,'')
		FROM commerce_sim_bank_approval a LEFT JOIN commerce_sim_card c ON c.account_id=a.account_id
		WHERE a.approval_id=? AND a.status<>'PENDING'`
	hgSimOpsCardColumns      = `SELECT c.card_id,c.user_id,c.last4,c.policy_version,a.account_id,a.balance_minor,a.version,a.control_version,a.frozen`
	hgSimOpsCardJoin         = ` JOIN commerce_sim_account a ON a.account_id=c.account_id AND a.account_kind='BUYER'`
	HGSimOpsCardByAccountSQL = hgSimOpsCardColumns + ` FROM commerce_sim_card c` + hgSimOpsCardJoin + ` WHERE c.account_id=?`
	// 按业务卡 ID 游标默认 51 条；精确用户或尾号分别走已存在的唯一键和 (last4,card_id)。
	HGSimOpsCardsSQL = hgSimOpsCardColumns + ` FROM commerce_sim_card c FORCE INDEX (PRIMARY)` + hgSimOpsCardJoin +
		` WHERE c.card_id<? ORDER BY c.card_id DESC LIMIT 51`
	HGSimOpsCardsByOwnerSQL = hgSimOpsCardColumns + ` FROM commerce_sim_card c` + hgSimOpsCardJoin +
		` WHERE c.user_id=? AND BINARY c.user_id=? AND c.card_id<? ORDER BY c.card_id DESC LIMIT 1`
	HGSimOpsCardsByLast4SQL = hgSimOpsCardColumns + ` FROM commerce_sim_card c FORCE INDEX (idx_commerce_sim_card_last4)` + hgSimOpsCardJoin +
		` WHERE c.last4=? AND c.card_id<? ORDER BY c.card_id DESC LIMIT 51`
	HGSimFixtureBankRoleSQL            = `INSERT INTO iam_roles(role_code,role_name,description,status,built_in) VALUES (?,'隔离银行夹具','实际 MFA 仅测试',1,0)`
	HGSimFixtureBankRolePermissionsSQL = `INSERT INTO iam_role_permissions(role_id,permission_id)
		SELECT r.id,p.id FROM iam_roles r JOIN iam_permissions p
			ON p.permission_code IN ('mall:sim_bank:read','mall:sim_bank:request','mall:sim_bank:approve') WHERE r.role_code=?`
	HGSimFixtureBankRoleBindSQL = `INSERT INTO iam_user_role_bindings(user_id,role_id,scope_type,scope_id,status,granted_by)
		SELECT ?,id,'global','',1,'sim-bank-fixture' FROM iam_roles WHERE role_code=?`
	HGSimFixtureBankAuditCountSQL     = `SELECT COUNT(*) FROM commerce_sim_bank_audit WHERE target_id=? AND operation=?`
	HGSimFixtureBankApprovalExpireSQL = `UPDATE commerce_sim_bank_approval SET expires_at=UTC_TIMESTAMP(3)-INTERVAL 1 SECOND
		WHERE approval_id=? AND status='PENDING'`
	HGSimFixtureBankNoticeOutboxSQL = `SELECT payload FROM outbox_event WHERE event_key=? AND event_name='mall.sim_bank.decided' ORDER BY id LIMIT 1`
)
