package repository

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"math"
	"regexp"
	"time"

	"MLC_GO/internal/events"
	hgevent "MLC_GO/internal/events/membership"
	"MLC_GO/internal/modules/membership/model"
	q "MLC_GO/internal/pkg/mysql/queries"
	"github.com/go-sql-driver/mysql"
)

var (
	HGErrRuleUnavailable = errors.New("当前成长任务无法发放奖励")
	HGErrReplayConflict  = errors.New("成长事件标识已绑定其他业务事实")
	HGErrUserNotFound    = errors.New("成长归属用户不存在")
	HGErrRuleNotFound    = errors.New("成长规则不存在")
	hgGrowthID           = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,64}$`)
)

// HGRewardFact 仅供可信业务生产者与消费者调用，不作为 HTTP 请求参数。
type HGRewardFact struct {
	UserID     string    // 由权威业务对象确认的奖励归属用户。
	EventID    string    // 持久化生产事件 ID，同一次投递保持一致。
	RuleCode   string    // 由各业务入口决定的成长规则编码。
	SourceType string    // 业务来源类别，最长 32 个 ASCII 字符。
	SourceID   string    // 跨事件重放稳定的业务来源标识。
	OccurredAt time.Time // 业务权威发生时间，从事件持久化头或对象读取。
	SpendCent  uint64    // 合格交易实付人民币分，固定奖励填 0。
}

// HGCheckIn 在权威时钟下向本人发放每日奖励，同一个业务日可安全重放。
func (r *HGRepository) HGCheckIn(ctx context.Context, userID string, zone *time.Location) (model.HGRewardResult, error) {
	return r.hgReward(ctx, HGRewardFact{UserID: userID, RuleCode: model.HGCheckInRule, SourceType: "CHECKIN"}, zone, true)
}

// HGGrantGrowth 处理可信事件。已停用规则仍记录 Inbox，使重投保持原有结果。
func (r *HGRepository) HGGrantGrowth(ctx context.Context, fact HGRewardFact, zone *time.Location) (model.HGRewardResult, error) {
	if fact.RuleCode == model.HGCheckInRule || !hgGrowthID.MatchString(fact.RuleCode) ||
		!hgGrowthID.MatchString(fact.EventID) || !hgGrowthID.MatchString(fact.SourceID) ||
		len(fact.SourceType) > 32 || !hgGrowthID.MatchString(fact.SourceType) || fact.OccurredAt.IsZero() {
		return model.HGRewardResult{}, errors.New("无效的会员成长事实")
	}
	return r.hgReward(ctx, fact, zone, false)
}

func (r *HGRepository) hgReward(ctx context.Context, fact HGRewardFact, zone *time.Location, checkIn bool) (model.HGRewardResult, error) {
	if zone == nil || fact.UserID == "" {
		return model.HGRewardResult{}, errors.New("会员成长缺少用户或业务时区")
	}
	var last model.HGRewardResult
	for attempt := 0; ; attempt++ {
		res, err := r.hgRewardOnce(ctx, fact, zone, checkIn)
		if err == nil {
			return res, nil
		}
		last = res
		var mysqlErr *mysql.MySQLError
		if !errors.As(err, &mysqlErr) || (mysqlErr.Number != 1205 && mysqlErr.Number != 1213) || attempt >= 2 {
			return last, err
		}
		select {
		case <-ctx.Done():
			return model.HGRewardResult{}, ctx.Err()
		case <-time.After(time.Duration(attempt+1) * 15 * time.Millisecond):
		}
	}
}

func (r *HGRepository) hgRewardOnce(ctx context.Context, fact HGRewardFact, zone *time.Location, checkIn bool) (model.HGRewardResult, error) {
	var result model.HGRewardResult
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()

	// 固定先锁用户。创建档案、并行签到和同用户其他成长事件共享此锁序。
	if err := tx.QueryRowContext(ctx, q.HGMembershipUserLockSQL, fact.UserID).Scan(&fact.UserID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return result, errors.Join(HGErrUserNotFound, err)
		}
		return result, err
	}
	if checkIn {
		if err := tx.QueryRowContext(ctx, q.HGMembershipNowSQL).Scan(&fact.OccurredAt); err != nil {
			return result, err
		}
		fact.SourceID = fact.OccurredAt.In(zone).Format(time.DateOnly)
		fact.EventID = "checkin:" + fact.SourceID
	}
	if _, err := tx.ExecContext(ctx, q.HGMembershipProfileInitSQL, fact.UserID); err != nil {
		return result, err
	}
	profile := &result.Profile
	if err := tx.QueryRowContext(ctx, q.HGMembershipProfileForRewardSQL, fact.UserID).Scan(
		&profile.UserID, &profile.Experience, &profile.Level, &profile.LevelConfigVersion, &profile.Version); err != nil {
		return result, err
	}

	fact.OccurredAt = fact.OccurredAt.UTC().Truncate(time.Millisecond)
	result.Day = fact.OccurredAt.In(zone).Format(time.DateOnly)
	rule, err := hgRule(ctx, tx, fact.RuleCode, fact.OccurredAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return result, errors.Join(HGErrRuleNotFound, err)
		}
		return result, err
	}
	key := hgGrantKey(rule, fact.SourceID, result.Day)
	if err := r.hgApplyReward(ctx, tx, fact, rule, key, &result); err != nil {
		return result, err
	}
	if checkIn {
		if result.LedgerID == 0 {
			return result, HGErrRuleUnavailable
		}
		dailyLedgerID, dailyDelta := result.LedgerID, result.Delta
		if err := r.hgCheckInStreak(ctx, tx, fact, result.Day, &result); err != nil {
			return result, err
		}
		// 每日签到流水保持该签到日的原事实，周期奖励单独通过 Streak 字段返回。
		result.LedgerID, result.Delta = dailyLedgerID, dailyDelta
	}
	if err := tx.Commit(); err != nil {
		return model.HGRewardResult{}, err
	}
	return result, nil
}

// hgCheckInStreak 在持有用户行锁的同一事务内，根据已持久化的有效签到业务日推进七天周期。
// 漏签使连续链中断；连续满 7 天当天发放一次 continuous_checkin，随后周期归零重算。
// 重放当天签到时读取该日已保存的周期位置及原周期奖励流水，不重复发放。
func (r *HGRepository) hgCheckInStreak(ctx context.Context, tx *sql.Tx, fact HGRewardFact, day string, result *model.HGRewardResult) error {
	currentDay, err := time.ParseInLocation(time.DateOnly, day, time.UTC)
	if err != nil {
		return err
	}
	days, err := hgReadCheckInDays(ctx, tx, fact.UserID, currentDay)
	if err != nil {
		return err
	}
	chain := hgResolveCycleDay(currentDay, days)
	if value, ok := days[day]; !ok || !value.Valid {
		if _, err := tx.ExecContext(ctx, q.HGMembershipCheckInCycleSQL, chain, fact.UserID, day); err != nil {
			return err
		}
	}
	result.StreakDays = chain
	if chain != model.HGStreakCycleDays {
		return nil
	}

	streakFact := HGRewardFact{
		UserID: fact.UserID, EventID: "checkin-cycle:" + day, RuleCode: model.HGStreakCheckInRule,
		SourceType: "CHECKIN", SourceID: day, OccurredAt: fact.OccurredAt,
	}
	streakRule, err := hgRule(ctx, tx, model.HGStreakCheckInRule, fact.OccurredAt)
	if err != nil {
		return err
	}
	// 周期完成日天然互不重叠，以 SOURCE:完成日 作为幂等键；重放沿用 Inbox 与原流水。
	streakKey := hgGrantKey(streakRule, streakFact.SourceID, day)
	streakResult := model.HGRewardResult{Profile: result.Profile, Day: day}
	if err := r.hgApplyReward(ctx, tx, streakFact, streakRule, streakKey, &streakResult); err != nil {
		return err
	}
	result.Profile = streakResult.Profile
	if streakResult.LedgerID != 0 {
		result.StreakLedger, result.StreakDelta = streakResult.LedgerID, streakResult.Delta
	}
	return nil
}

func hgReadCheckInDays(ctx context.Context, db hgGrowthReader, userID string, currentDay time.Time) (map[string]sql.NullInt64, error) {
	startDay := currentDay.AddDate(0, 0, -(model.HGStreakCycleDays - 1)).Format(time.DateOnly)
	endDay := currentDay.Format(time.DateOnly)
	rows, err := db.QueryContext(ctx, q.HGMembershipCheckInDaysSQL, userID, startDay, endDay)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	days := make(map[string]sql.NullInt64, model.HGStreakCycleDays)
	for rows.Next() {
		var businessDate time.Time
		var stored sql.NullInt64
		if err := rows.Scan(&businessDate, &stored); err != nil {
			return nil, err
		}
		days[businessDate.Format(time.DateOnly)] = stored
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return days, nil
}

func hgResolveCycleDay(currentDay time.Time, days map[string]sql.NullInt64) uint32 {
	if value, ok := days[currentDay.Format(time.DateOnly)]; ok && value.Valid &&
		value.Int64 >= 1 && value.Int64 <= model.HGStreakCycleDays {
		return uint32(value.Int64)
	}
	chain := uint32(1)
	for offset := 1; offset < model.HGStreakCycleDays; offset++ {
		expected := currentDay.AddDate(0, 0, -offset).Format(time.DateOnly)
		value, ok := days[expected]
		if !ok || (value.Valid && value.Int64 == model.HGStreakCycleDays) {
			break // 断签或前一天刚完成周期，本周期从当天重新开始。
		}
		chain++
		if value.Valid && value.Int64 >= 1 && value.Int64 < model.HGStreakCycleDays {
			chain = uint32(value.Int64) + 1
			break
		}
	}
	return chain
}

// HGTasks 读取本人当前真实已接入的任务状态：仅包含 HTTP 可执行的每日签到及由签到事实驱动的连续七天奖励。
// 未接入权威来源或未接管的规则不返回，避免向客户端展示无法完成的“去完成”入口。
func (r *HGRepository) HGTasks(ctx context.Context, userID string, zone *time.Location) ([]model.HGTaskProgress, error) {
	if userID == "" || zone == nil {
		return nil, errors.New("查询会员任务缺少用户或业务时区")
	}
	var canonical string
	var now time.Time
	if err := r.db.QueryRowContext(ctx, q.HGMembershipTasksNowSQL, userID).Scan(&canonical, &now); err != nil {
		return nil, err
	}
	now = now.UTC().Truncate(time.Millisecond)
	day := now.In(zone).Format(time.DateOnly)
	currentDay, err := time.ParseInLocation(time.DateOnly, day, time.UTC)
	if err != nil {
		return nil, err
	}
	days, err := hgReadCheckInDays(ctx, r.db, userID, currentDay)
	if err != nil {
		return nil, err
	}
	_, todayCheckedIn := days[day]
	cycleDay := hgResolveCycleDay(currentDay, days)
	completedStreak := cycleDay
	if !todayCheckedIn {
		// 今天未签到时只展示截至昨日实际已完成的连续位置，不预加今天这一格。
		yesterday := currentDay.AddDate(0, 0, -1)
		completedStreak = hgResolveCycleDay(yesterday, days)
		if completedStreak >= model.HGStreakCycleDays {
			completedStreak = 0 // 昨日已完成一个七天周期，今日签到后开启新周期。
		}
		cycleDay = completedStreak
	}
	completedCycleToday := todayCheckedIn && cycleDay == model.HGStreakCycleDays

	tasks := make([]model.HGTaskProgress, 0, 2)
	dailyRule, err := hgRule(ctx, r.db, model.HGCheckInRule, now)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if err == nil {
		var count uint32
		var earned uint64
		err := r.db.QueryRowContext(ctx, q.HGMembershipDailyRuleSQL, userID, day, model.HGCheckInRule).Scan(&count, &earned)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		target := uint32(1)
		if dailyRule.MaxDailyCount > 0 {
			target = dailyRule.MaxDailyCount
		}
		tasks = append(tasks, model.HGTaskProgress{
			RuleCode: dailyRule.Code, Name: dailyRule.Name, RewardEXP: dailyRule.RewardEXP, Period: dailyRule.Period,
			Current: min(count, target), Target: target, EarnedEXP: earned,
			CompletedToday: todayCheckedIn || count >= target, Enabled: dailyRule.Enabled,
		})
	}
	streakRule, err := hgRule(ctx, r.db, model.HGStreakCheckInRule, now)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if err == nil {
		var streakCount uint32
		var streakEarned uint64
		if err := r.db.QueryRowContext(ctx, q.HGMembershipDailyRuleSQL, userID, day, model.HGStreakCheckInRule).
			Scan(&streakCount, &streakEarned); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		tasks = append(tasks, model.HGTaskProgress{
			RuleCode: streakRule.Code, Name: streakRule.Name, RewardEXP: streakRule.RewardEXP, Period: streakRule.Period,
			Current: cycleDay, Target: model.HGStreakCycleDays, CompletedToday: completedCycleToday,
			EarnedEXP: streakEarned, Enabled: streakRule.Enabled,
		})
	}
	return tasks, nil
}

func hgGrantKey(rule model.HGRule, source, day string) [32]byte {
	scope := "source:" + source
	switch rule.Period {
	case "DAILY":
		scope = "day:" + day
	case "LIFETIME":
		scope = "lifetime"
	}
	return sha256.Sum256([]byte(rule.Code + "\x00" + scope))
}

func (r *HGRepository) hgApplyReward(ctx context.Context, tx *sql.Tx, fact HGRewardFact, rule model.HGRule, key [32]byte, result *model.HGRewardResult) error {
	if fact.EventID == "" {
		return errors.New("会员成长幂等事件标识不能为空")
	}
	var seenKey []byte
	inboxErr := tx.QueryRowContext(ctx, q.HGMembershipInboxReadSQL, fact.UserID, fact.EventID).Scan(&seenKey)
	if inboxErr == nil && !bytes.Equal(seenKey, key[:]) {
		return HGErrReplayConflict
	}
	if inboxErr != nil && !errors.Is(inboxErr, sql.ErrNoRows) {
		return inboxErr
	}
	awardErr := tx.QueryRowContext(ctx, q.HGMembershipRewardReadSQL, fact.UserID, key[:]).Scan(&result.LedgerID, &result.Delta)
	if awardErr != nil && !errors.Is(awardErr, sql.ErrNoRows) {
		return awardErr
	}
	if inboxErr == nil {
		result.Replay = true
		return nil
	}
	if _, err := tx.ExecContext(ctx, q.HGMembershipInboxInsertSQL, fact.UserID, fact.EventID, key[:]); err != nil {
		return err
	}
	if awardErr == nil {
		result.Replay = true
		return nil
	}
	if !rule.Enabled {
		return nil
	}

	var count uint32
	var dailyEXP uint64
	err := tx.QueryRowContext(ctx, q.HGMembershipDailyRuleSQL, fact.UserID, result.Day, rule.Code).Scan(&count, &dailyEXP)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	amount, err := hgRewardAmount(rule, fact.SpendCent, count, dailyEXP)
	if err != nil {
		return err
	}
	return r.hgPersistReward(ctx, tx, fact, rule, key, result, amount)
}

func hgRewardAmount(rule model.HGRule, spend uint64, count uint32, dailyEXP uint64) (uint64, error) {
	if rule.MaxDailyCount != 0 && count >= rule.MaxDailyCount {
		return 0, nil
	}
	units := uint64(1)
	if rule.SpendStepCent != 0 {
		units = spend / rule.SpendStepCent
	}
	if rule.MaxDailyEXP != 0 {
		if dailyEXP >= rule.MaxDailyEXP {
			return 0, nil
		}
		remaining := rule.MaxDailyEXP - dailyEXP
		if units != 0 && rule.RewardEXP > remaining/units {
			return remaining, nil
		}
	}
	if units != 0 && rule.RewardEXP > math.MaxInt64/units {
		return 0, errors.New("会员成长奖励超出整数范围")
	}
	return units * rule.RewardEXP, nil
}

func (r *HGRepository) hgPersistReward(ctx context.Context, tx *sql.Tx, fact HGRewardFact, rule model.HGRule, key [32]byte, result *model.HGRewardResult, amount uint64) error {
	profile := &result.Profile
	if amount > math.MaxInt64 || amount > math.MaxUint64-profile.Experience || profile.Version == math.MaxUint64 {
		return errors.New("会员成长余额或版本超出范围")
	}
	levels, err := hgLevels(ctx, tx)
	if err != nil {
		return err
	}
	newEXP := profile.Experience + amount
	before := model.HGLevelForExperience(levels, profile.Experience)
	after := model.HGLevelForExperience(levels, newEXP)
	row, err := tx.ExecContext(ctx, q.HGMembershipRewardInsertSQL, fact.UserID, fact.EventID, key[:], rule.Code,
		rule.Version, fact.SourceType, fact.SourceID, amount, profile.Experience, newEXP, before.Level, after.Level, fact.OccurredAt)
	if err != nil {
		return err
	}
	ledgerID, err := row.LastInsertId()
	if err != nil {
		return err
	}
	result.LedgerID, result.Delta = uint64(ledgerID), int64(amount)
	if amount == 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, q.HGMembershipDailyAdvanceSQL, fact.UserID, result.Day, rule.Code, amount); err != nil {
		return err
	}
	updated, err := tx.ExecContext(ctx, q.HGMembershipProfileAdvanceSQL, newEXP, after.Level, after.Version, fact.UserID, profile.Version)
	if err != nil {
		return err
	}
	if count, err := updated.RowsAffected(); err != nil || count != 1 {
		return errors.New("会员成长版本更新失败")
	}
	profile.Experience, profile.Level, profile.LevelConfigVersion, profile.Version = newEXP, after.Level, after.Version, profile.Version+1
	return r.outbox.SaveTx(ctx, tx, hgevent.HGGrowthChanged{
		EventMeta: events.NewEventMeta(ctx), UserID: fact.UserID, ProfileVersion: profile.Version,
		Experience: newEXP, Delta: int64(amount), LevelBefore: before.Level, LevelAfter: after.Level,
	})
}
