package SQLQueriesPackage

const (
	// 开卡事务锁可信用户唯一行；外键拒绝已拥有模拟卡用户的物理删除。
	HGSimCardUserLockSQL = `SELECT user_id FROM users WHERE user_id=? AND BINARY user_id=? FOR UPDATE`
	HGSimPolicyReadSQL   = `SELECT version,initial_minor,enabled FROM commerce_sim_bank_policy WHERE id=1 FOR SHARE`
	HGSimCardReadSQL     = `SELECT c.card_id,c.account_id,c.last4,c.policy_version,a.balance_minor,a.frozen
		FROM commerce_sim_card c JOIN commerce_sim_account a ON a.account_id=c.account_id AND a.account_kind='BUYER'
		WHERE c.user_id=? AND BINARY c.user_id=?`
	HGSimCardInsertSQL = `INSERT INTO commerce_sim_card(card_id,user_id,account_id,last4,policy_version) VALUES (?,?,?,?,?)`

	// 账户创建按类型与主体唯一；已存在的账户不会覆盖余额或更换账户标识。
	HGSimAccountFindSQL   = `SELECT account_id FROM commerce_sim_account WHERE account_kind=? AND owner_key=?`
	HGSimAccountInsertSQL = `INSERT INTO commerce_sim_account(account_id,account_kind,owner_key) VALUES (?,?,?)`
	HGSimAccountLockSQL   = `SELECT account_kind,balance_minor,version,frozen,control_version FROM commerce_sim_account WHERE account_id=? FOR UPDATE`
	HGSimAccountUpdateSQL = `UPDATE commerce_sim_account SET balance_minor=?,version=version+1 WHERE account_id=? AND version=?`

	// 同事务匹配永久业务唯一键、两个账户余额及对应的借贷分录。
	HGSimLedgerReplaySQL = `SELECT ledger_tx_id,debit_account_id,credit_account_id,amount_minor FROM commerce_sim_ledger_tx WHERE biz_type=? AND biz_id=?`
	HGSimLedgerInsertSQL = `INSERT INTO commerce_sim_ledger_tx(ledger_tx_id,biz_type,biz_id,debit_account_id,credit_account_id,amount_minor) VALUES (?,?,?,?,?,?)`
	HGSimEntryInsertSQL  = `INSERT INTO commerce_sim_ledger_entry(ledger_tx_id,line_no,account_id,account_version,delta_minor,balance_after_minor)
		VALUES (?,1,?,?,?,?),(?,2,?,?,?,?)`

	// 本人流水按账户/版本索引最多取 21 行，仅返回本人一侧的变化。
	HGSimCardEntriesSQL = `SELECT e.ledger_tx_id,t.biz_type,e.delta_minor,e.balance_after_minor,e.account_version,e.created_at
		FROM commerce_sim_ledger_entry e JOIN commerce_sim_ledger_tx t ON t.ledger_tx_id=e.ledger_tx_id
		WHERE e.account_id=? AND e.account_version<=? ORDER BY e.account_version DESC LIMIT 21`

	// 仅供独占集成环境校验指定测试用户初始发放的两条分录。
	HGSimFixtureInitBalanceSQL = `SELECT COUNT(*),COALESCE(SUM(e.delta_minor),0)
		FROM commerce_sim_ledger_tx t JOIN commerce_sim_ledger_entry e ON e.ledger_tx_id=t.ledger_tx_id WHERE t.biz_type='INIT' AND t.biz_id=?`
)
