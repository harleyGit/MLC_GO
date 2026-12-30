package SQLQueriesPackage

const (
	// PIN 凭证按本人唯一键查询；耗时验证在事务外，消费挑战时锁定并复核版本。
	HGSimPINReadSQL           = `SELECT salt,pin_hash,pepper_version,version,failed_count,locked_until FROM commerce_sim_pin WHERE user_id=? AND BINARY user_id=?`
	HGSimPINLockSQL           = HGSimPINReadSQL + ` FOR UPDATE`
	HGSimPINInsertSQL         = `INSERT INTO commerce_sim_pin(user_id,salt,pin_hash,pepper_version) VALUES (?,?,?,1)`
	HGSimPINResetSQL          = `UPDATE commerce_sim_pin SET salt=?,pin_hash=?,pepper_version=1,version=version+1,failed_count=0,locked_until=NULL WHERE user_id=? AND version=?`
	HGSimPINUpdateFailuresSQL = `UPDATE commerce_sim_pin SET failed_count=?,locked_until=? WHERE user_id=? AND version=?`

	// 通过一对一绑定及权威支付类型查验本人的当前付款；所有命令先锁 commerce_order 再锁支付。
	hgSimPaymentColumns = `SELECT s.order_id,s.version,p.amount,p.currency,p.payment_status,p.expire_at,UTC_TIMESTAMP(3)`
	hgSimPaymentSource  = ` FROM commerce_sim_order s JOIN commerce_order o ON o.trade_order_id=s.order_id AND o.checkout_mode=2
		JOIN payment_order p ON p.payment_id=s.payment_id AND p.trade_order_id=s.order_id
		AND BINARY p.user_id=BINARY o.user_id AND p.amount=o.total_cent AND p.currency='CNY'
		AND p.payment_type='VIRTUAL_CARD' AND p.channel='MLC_VIRTUAL_BANK'
		WHERE s.payment_id=? AND o.user_id=? AND BINARY o.user_id=?`
	HGSimPaymentReadSQL = hgSimPaymentColumns + hgSimPaymentSource
	// 收银台与结果页按 payment_id 唯一键读取同一版本订单摘要，不额外查询商品或收货人。
	HGPaymentSummarySQL     = hgSimPaymentColumns + `,o.title,o.quantity,s.refunded_minor,s.after_sale_status` + hgSimPaymentSource
	HGSimChallengeInsertSQL = `INSERT INTO commerce_sim_payment_challenge(challenge_id,payment_id,user_id,session_digest,card_id,amount_minor,currency,order_version,pin_version,expires_at)
		VALUES (?,?,?,?,?,?,?,?,?,?)`
	// 持有订单锁后，按 (payment_id,expires_at) 仅失效本人两分钟内仍活跃的原授权，不更改消费事实。
	HGPaymentExpireChallengesSQL = `UPDATE commerce_sim_payment_challenge SET expires_at=UTC_TIMESTAMP(3)
		WHERE payment_id=? AND user_id=? AND expires_at>UTC_TIMESTAMP(3) AND used_at IS NULL`
	HGSimChallengeReadSQL = `SELECT session_digest,card_id,amount_minor,currency,order_version,pin_version,expires_at,used_at
		FROM commerce_sim_payment_challenge WHERE challenge_id=? AND payment_id=? AND user_id=?`
	HGSimChallengeLockSQL    = HGSimChallengeReadSQL + ` FOR UPDATE`
	HGSimChallengeConsumeSQL = `UPDATE commerce_sim_payment_challenge SET used_at=UTC_TIMESTAMP(3)
		WHERE challenge_id=? AND used_at IS NULL AND expires_at>UTC_TIMESTAMP(3)`
	// 通过尝试主键及挑战主键核对原会话、渠道与尝试号，已消费的授权不再检查到期时间。
	HGSimAttemptReadSQL = `SELECT a.challenge_id,a.card_id,a.result_code,c.session_digest
		FROM commerce_sim_payment_attempt a JOIN commerce_sim_payment_challenge c
		ON c.challenge_id=a.challenge_id AND c.payment_id=a.payment_id AND c.user_id=a.user_id AND c.card_id=a.card_id
		WHERE a.payment_id=? AND a.attempt_id=? AND a.user_id=?`
	HGSimAttemptInsertSQL = `INSERT INTO commerce_sim_payment_attempt(payment_id,attempt_id,challenge_id,user_id,card_id,result_code) VALUES(?,?,?,?,?,?)`
	// 维护演练按本次唯一支付单找到成功尝试，不读取挑战或凭证。
	HGSimFixtureSuccessfulAttemptSQL = `SELECT attempt_id FROM commerce_sim_payment_attempt
		WHERE payment_id=? AND user_id=? AND result_code=200 ORDER BY attempt_id LIMIT 1`
)
