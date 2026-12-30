package SQLQueriesPackage

const (
	// HGMembershipTasksNowSQL 按唯一用户标识确认本人存在并读权威时钟。
	HGMembershipTasksNowSQL = `SELECT user_id,UTC_TIMESTAMP(3) FROM users WHERE user_id=?`

	// HGMembershipCheckInDaysSQL 按用户近七个业务日走主键范围，仅返回成功签到，足够回溯七天周期边界。
	HGMembershipCheckInDaysSQL = `SELECT d.business_date,COALESCE(d.checkin_cycle_days,IF(s.grant_count>0,7,NULL))
		FROM membership_daily_counters d
		LEFT JOIN membership_daily_counters s ON s.user_id=d.user_id AND s.business_date=d.business_date AND s.rule_code='continuous_checkin'
		WHERE d.user_id=? AND d.business_date BETWEEN ? AND ? AND d.rule_code='daily_checkin' AND d.grant_count>0
		ORDER BY d.business_date DESC LIMIT 7`

	// HGMembershipCheckInCycleSQL 只更新本事务新增的日计数，调用方先锁定同一用户。
	HGMembershipCheckInCycleSQL = `UPDATE membership_daily_counters SET checkin_cycle_days=?
		WHERE user_id=? AND business_date=? AND rule_code='daily_checkin' AND checkin_cycle_days IS NULL`
)
