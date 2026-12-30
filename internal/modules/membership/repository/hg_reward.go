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
)

var (
	HGErrRuleUnavailable = errors.New("当前成长任务无法发放奖励")
	HGErrReplayConflict  = errors.New("成长事件标识已绑定其他业务事实")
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
	var result model.HGRewardResult
	if zone == nil || fact.UserID == "" {
		return result, errors.New("会员成长缺少用户或业务时区")
	}
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()

	// 固定先锁用户。创建档案、并行签到和同用户其他成长事件共享此锁序。
	if err := tx.QueryRowContext(ctx, q.HGMembershipUserLockSQL, fact.UserID).Scan(&fact.UserID); err != nil {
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
		return result, err
	}
	key := hgGrantKey(rule, fact.SourceID, result.Day)
	if err := r.hgApplyReward(ctx, tx, fact, rule, key, &result); err != nil {
		return result, err
	}
	if checkIn && result.LedgerID == 0 {
		return result, HGErrRuleUnavailable
	}
	if err := tx.Commit(); err != nil {
		return model.HGRewardResult{}, err
	}
	return result, nil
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
