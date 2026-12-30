package repository

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"math"
	"strconv"
	"time"

	"MLC_GO/internal/events"
	hgevent "MLC_GO/internal/events/membership"
	"MLC_GO/internal/modules/membership/model"
	"MLC_GO/internal/outbox"
	q "MLC_GO/internal/pkg/mysql/queries"
)

const hgOrderRule = "order_completed"

// HGErrOrderGrowthMismatch 表示消息与已落库权威订单状态不符，属于不可原地重试的终态错误。
var HGErrOrderGrowthMismatch = errors.New("会员订单成长事件与权威状态不一致")

type hgOrderGrowth struct {
	completion      uint64    // 收货时的整数净人民币分。
	net             uint64    // 当前扣除退款后的整数人民币分。
	completedAt     time.Time // 收货 UTC 时刻，确定原规则时点。
	sourceVersion   uint64    // 最新完成或退款的原订单版本。
	changedAt       time.Time // 最新完成或退款的 UTC 时刻。
	appliedVersion  uint64    // 成长已经同步覆盖的原订单版本。
	remainingReward uint64    // 此订单尚未撤销的 EXP。
}

func hgReadOrderGrowth(ctx context.Context, tx *sql.Tx, orderID, userID string) (hgOrderGrowth, error) {
	var result hgOrderGrowth
	err := tx.QueryRowContext(ctx, q.HGMembershipOrderGrowthLockSQL, orderID, userID).Scan(
		&result.completion, &result.net, &result.completedAt, &result.sourceVersion, &result.changedAt, &result.appliedVersion, &result.remainingReward)
	return result, err
}

func hgLockMemberUser(ctx context.Context, tx *sql.Tx, userID string) error {
	var user string
	return tx.QueryRowContext(ctx, q.HGMembershipUserLockSQL, userID).Scan(&user)
}

// HGRecordOrderCompletedTx 在原订单已锁定后同时记录订单成长事实并发放 EXP，共用原订单事务和 Outbox。
func HGRecordOrderCompletedTx(ctx context.Context, tx *sql.Tx, box *outbox.Repository, repo *HGRepository, zone *time.Location, fact hgevent.HGOrderGrowthChanged) error {
	if zone == nil || fact.OrderID == "" || fact.UserID == "" || fact.CompletedAt.IsZero() || fact.CompletionCent != fact.NetCent || fact.OrderVersion == 0 {
		return errors.New("无效的订单完成成长事实")
	}
	// 锁定顺序先用户后订单事实，订单调用方必须尚未锁住会被另一写者竞争的本表行；本库重试死锁。
	if err := hgLockMemberUser(ctx, tx, fact.UserID); err != nil {
		return err
	}
	fact.EventMeta = events.NewEventMeta(ctx)
	fact.CompletedAt = fact.CompletedAt.UTC().Truncate(time.Millisecond)
	fact.OccurredAt = fact.OccurredAt.UTC().Truncate(time.Millisecond)
	if _, err := tx.ExecContext(ctx, q.HGMembershipOrderGrowthCreateSQL, fact.OrderID, fact.UserID,
		fact.CompletionCent, fact.NetCent, fact.CompletedAt, fact.OrderVersion, fact.OccurredAt); err != nil {
		return err
	}
	profile, err := hgTxProfile(ctx, tx, fact.UserID)
	if err != nil {
		return err
	}
	rule, err := hgRule(ctx, tx, hgOrderRule, fact.CompletedAt)
	if err != nil {
		return err
	}
	if rule.Enabled && (rule.Period != "SOURCE" || rule.SpendStepCent == 0) {
		return errors.New("订单成长规则必须按订单和整数消费单位发放")
	}
	day := fact.CompletedAt.In(zone).Format(time.DateOnly)
	key := hgGrantKey(rule, fact.OrderID, day)
	applied := int64(0)
	if rule.Enabled {
		// 确定性事件 ID 与订单 grant key 绑定，避免同一买家多笔订单共用空 Inbox 键而冲突。
		eventID := "oc_" + hex.EncodeToString(key[:16])
		applied, err = repo.hgApplyTxReward(ctx, tx, HGRewardFact{UserID: fact.UserID, EventID: eventID, RuleCode: hgOrderRule, SourceType: "ORDER",
			SourceID: fact.OrderID, OccurredAt: fact.CompletedAt, SpendCent: fact.CompletionCent}, rule, key, day, profile)
		if err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, q.HGMembershipOrderGrowthProcessedSQL, fact.OrderVersion, uint64(applied), fact.OrderID, 0); err != nil {
		return err
	}
	return box.SaveTx(ctx, tx, fact)
}

func hgTxProfile(ctx context.Context, tx *sql.Tx, userID string) (*model.HGProfile, error) {
	if _, err := tx.ExecContext(ctx, q.HGMembershipProfileInitSQL, userID); err != nil {
		return nil, err
	}
	profile := &model.HGProfile{}
	err := tx.QueryRowContext(ctx, q.HGMembershipProfileForRewardSQL, userID).Scan(
		&profile.UserID, &profile.Experience, &profile.Level, &profile.LevelConfigVersion, &profile.Version)
	return profile, err
}

func (r *HGRepository) hgApplyTxReward(ctx context.Context, tx *sql.Tx, fact HGRewardFact, rule model.HGRule, key [32]byte, day string, profile *model.HGProfile) (int64, error) {
	result := model.HGRewardResult{Profile: *profile, Day: day}
	if err := r.hgApplyReward(ctx, tx, fact, rule, key, &result); err != nil {
		return 0, err
	}
	if result.LedgerID == 0 {
		return 0, errors.New("订单成长奖励与当前规则计算不一致")
	}
	*profile = result.Profile
	return result.Delta, nil
}

// HGRecordOrderRefundTx 在原退款已持久化的同一事务中，撤销新规则之后的差额 EXP 并投递权威净额。
func HGRecordOrderRefundTx(ctx context.Context, tx *sql.Tx, box *outbox.Repository, repo *HGRepository, zone *time.Location, fact hgevent.HGOrderGrowthChanged) error {
	if zone == nil {
		return errors.New("会员订单退款缺少业务时区")
	}
	if err := hgLockMemberUser(ctx, tx, fact.UserID); err != nil {
		return err
	}
	prior, err := hgReadOrderGrowth(ctx, tx, fact.OrderID, fact.UserID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // 历史未参与成长订单没有奖励可撤销。
	}
	if err != nil {
		return err
	}
	if prior.sourceVersion >= fact.OrderVersion {
		return nil // 同一退款或更晚的权威净额已经处理，重放安全跳过。
	}
	fact.EventMeta = events.NewEventMeta(ctx)
	fact.OccurredAt = fact.OccurredAt.UTC().Truncate(time.Millisecond)
	result, err := tx.ExecContext(ctx, q.HGMembershipOrderGrowthRefundSQL, fact.NetCent, fact.OrderVersion, fact.OccurredAt,
		fact.OrderID, fact.UserID, fact.OrderVersion, fact.NetCent)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return errors.New("会员订单退款事实未推进")
	}
	profile, err := hgTxProfile(ctx, tx, fact.UserID)
	if err != nil {
		return err
	}
	prior.sourceVersion = fact.OrderVersion
	prior.changedAt = fact.OccurredAt
	prior.net = fact.NetCent
	day := prior.completedAt.In(zone).Format(time.DateOnly)
	key := hgGrantKey(model.HGRule{Code: hgOrderRule, Period: "SOURCE"}, fact.OrderID, day)
	if prior.remainingReward > 0 && prior.net < prior.completion {
		prior.remainingReward, err = repo.hgRevokeOrderDelta(ctx, tx, profile, fact.OrderID, prior, key)
		if err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, q.HGMembershipOrderGrowthProcessedSQL, prior.sourceVersion, prior.remainingReward, fact.OrderID, prior.appliedVersion)
	if err != nil {
		return err
	}
	fact.CompletedAt, fact.CompletionCent = prior.completedAt, prior.completion
	return box.SaveTx(ctx, tx, fact)
}

// HGSyncOrderGrowth 消费订单成长事件。原订单事务已同步写入奖励，本方法只做只读版本一致性核对，不抢用户写锁。
func (r *HGRepository) HGSyncOrderGrowth(ctx context.Context, eventID string, event hgevent.HGOrderGrowthChanged, zone *time.Location) (model.HGRewardResult, error) {
	var result model.HGRewardResult
	if zone == nil || event.UserID == "" || !hgGrowthID.MatchString(eventID) || !hgGrowthID.MatchString(event.OrderID) || event.OrderVersion == 0 {
		return result, HGErrOrderGrowthMismatch
	}
	var net uint64
	var processed, source uint64
	err := r.db.QueryRowContext(ctx, q.HGMembershipOrderGrowthReadSQL, event.OrderID, event.UserID).Scan(&net, &processed, &source)
	if errors.Is(err, sql.ErrNoRows) {
		// 事件对应的订单不存在或已清理，不可重试恢复，交由死信留档。
		return result, HGErrOrderGrowthMismatch
	}
	if err != nil {
		return result, err // 数据库暂时不可用，允许消费者原位重试。
	}
	if event.OrderVersion > source || processed < source {
		return result, HGErrOrderGrowthMismatch
	}
	result.Replay = true
	return result, nil
}

func (r *HGRepository) hgRevokeOrderDelta(ctx context.Context, tx *sql.Tx, profile *model.HGProfile, orderID string, order hgOrderGrowth, originalKey [32]byte) (uint64, error) {
	var original int64
	var rule model.HGRule
	if err := tx.QueryRowContext(ctx, q.HGMembershipOrderOriginalRewardSQL, profile.UserID, originalKey[:]).Scan(&original, &rule.Version); err != nil {
		return 0, err
	}
	if err := tx.QueryRowContext(ctx, q.HGMembershipOrderRewardRuleSQL, rule.Version).Scan(&rule.RewardEXP, &rule.SpendStepCent); err != nil {
		return 0, err
	}
	if original <= 0 || rule.SpendStepCent == 0 {
		return 0, errors.New("订单成长奖励原始记录无效")
	}
	rule.MaxDailyEXP = uint64(original)
	remaining, err := hgRewardAmount(rule, order.net, 0, 0)
	if err != nil || remaining > order.remainingReward {
		return 0, errors.New("订单成长冲正净额错误")
	}
	amount := order.remainingReward - remaining
	if amount == 0 {
		return remaining, nil
	}
	if amount > profile.Experience || amount > math.MaxInt64 || profile.Version == math.MaxUint64 {
		return 0, errors.New("订单成长冲正超出整数余额或版本范围")
	}
	levels, err := hgLevels(ctx, tx)
	if err != nil {
		return 0, err
	}
	balance := profile.Experience - amount
	before := model.HGLevelForExperience(levels, profile.Experience)
	after := model.HGLevelForExperience(levels, balance)
	// 冲正键与当前剩余净额绑定，多次部分退款不会合并错算，重试也不会写入第二条。
	undoKey := hgGrantKey(model.HGRule{Code: "order_refund", Period: "SOURCE"}, orderID+":"+strconv.FormatUint(order.sourceVersion, 10), order.completedAt.UTC().Format(time.DateOnly))
	revoked := -int64(amount)
	if _, err := tx.ExecContext(ctx, q.HGMembershipRewardInsertSQL, profile.UserID, "rf_"+hex.EncodeToString(undoKey[:16]), undoKey[:],
		hgOrderRule, rule.Version, "ORDER_REFUND", orderID, revoked, profile.Experience, balance, before.Level, after.Level, order.changedAt); err != nil {
		return 0, err
	}
	updated, err := tx.ExecContext(ctx, q.HGMembershipProfileAdvanceSQL, balance, after.Level, after.Version, profile.UserID, profile.Version)
	if err != nil {
		return 0, err
	}
	if count, err := updated.RowsAffected(); err != nil || count != 1 {
		return 0, errors.New("会员成长冲正版本更新失败")
	}
	profile.Experience, profile.Level, profile.LevelConfigVersion, profile.Version = balance, after.Level, after.Version, profile.Version+1
	return remaining, r.outbox.SaveTx(ctx, tx, hgevent.HGGrowthChanged{EventMeta: events.NewEventMeta(ctx), UserID: profile.UserID,
		ProfileVersion: profile.Version, Experience: balance, Delta: revoked, LevelBefore: before.Level, LevelAfter: after.Level})
}
