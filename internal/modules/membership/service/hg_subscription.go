package service

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"MLC_GO/internal/events"
	hgevent "MLC_GO/internal/events/membership"
	"MLC_GO/internal/modules/membership/model"
	"MLC_GO/internal/outbox"
	q "MLC_GO/internal/pkg/mysql/queries"
	"github.com/go-sql-driver/mysql"
)

var HGErrOrderNotFound = errors.New("会员订单不存在")

// HGSubscriptionService 管理平台付费会员订阅、虚拟履约和到期任务，所有权威事实写入 MySQL。
type HGSubscriptionService struct {
	db     *sql.DB            // 权威数据库连接池。
	outbox *outbox.Repository // 与订阅事务同库的 Outbox。
}

// HGNewSubscriptionService 装配付费订阅服务。
func HGNewSubscriptionService(db *sql.DB, topic string) *HGSubscriptionService {
	return &HGSubscriptionService{db: db, outbox: outbox.NewRepository(db, topic)}
}

// HGPlans 返回全部套餐（含停售状态供前端展示明确不可用原因）。
func (s *HGSubscriptionService) HGPlans(ctx context.Context) ([]model.HGPlan, error) {
	rows, err := s.db.QueryContext(ctx, q.HGMembershipPlansSQL)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	plans := make([]model.HGPlan, 0, 6)
	for rows.Next() {
		var plan model.HGPlan
		if err := rows.Scan(&plan.Code, &plan.Type, &plan.DurationDay, &plan.PriceCent, &plan.Version, &plan.Enabled, &plan.Sort); err != nil {
			return nil, err
		}
		plans = append(plans, plan)
	}
	return plans, rows.Err()
}

func hgScanPlan(row interface{ Scan(...any) error }) (model.HGPlan, error) {
	var plan model.HGPlan
	err := row.Scan(&plan.Code, &plan.Type, &plan.DurationDay, &plan.PriceCent, &plan.Version, &plan.Enabled, &plan.Sort)
	return plan, err
}

// HGPlan 读取指定套餐。
func (s *HGSubscriptionService) HGPlan(ctx context.Context, code string) (model.HGPlan, error) {
	return hgScanPlan(s.db.QueryRowContext(ctx, q.HGMembershipPlanSQL, code))
}

// HGQuoteForSKU 按已审核的 SKU 绑定套餐和权威订阅状态生成会员卡报价，拒绝未绑定或过期版本。
func (s *HGSubscriptionService) HGQuoteForSKU(ctx context.Context, db hgSubQuerier, userID, skuID string, now time.Time) (model.HGPriceQuote, error) {
	var plan model.HGPlan
	err := db.QueryRowContext(ctx, q.HGMembershipPlanSKUBindingSQL, skuID).
		Scan(&plan.Code, &plan.Version, &plan.Type, &plan.DurationDay, &plan.PriceCent, &plan.Enabled, &plan.Sort)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return model.HGPriceQuote{}, model.HGErrPlanUnavailable
		}
		return model.HGPriceQuote{}, err
	}
	sub, err := hgReadSubscription(ctx, db, userID)
	if err != nil {
		return model.HGPriceQuote{}, err
	}
	return model.HGQuoteMembership(sub, plan, now)
}

// HGCreateFulfillmentTx 在商品订单、锁定库存和支付单的同一事务中冻结会员卡履约参数。
func HGCreateFulfillmentTx(ctx context.Context, tx *sql.Tx, userID, orderID, orderItemID string, quote model.HGPriceQuote) error {
	if orderID == "" || orderItemID == "" || userID == "" || quote.PlanCode == "" || quote.PlanVer == 0 || quote.PayCent < 1 || quote.Days <= 0 {
		return errors.New("会员履约报价缺少受信参数")
	}
	_, err := tx.ExecContext(ctx, q.HGMembershipFulfillmentInsertSQL, orderID, orderItemID, orderItemID+":membership_fulfillment", userID,
		quote.PlanCode, quote.PlanVer, quote.Type, quote.Days, quote.PayCent, quote.Kind)
	return err
}

// HGCheckOrderPayableTx 在扣款前校验当前档位和同用户已付款的待履约档位。持有用户锁直到扣款提交。
func HGCheckOrderPayableTx(ctx context.Context, tx *sql.Tx, orderID, userID string, amount int64) error {
	if err := hgLockUserRow(ctx, tx, userID); err != nil {
		return err
	}
	f, err := sLockFulfillment(ctx, tx, orderID)
	if err != nil {
		return err
	}
	if f.userID != userID || f.priceCent != amount || f.status != "PENDING_PAYMENT" {
		return model.HGErrQuoteConflict
	}
	now, err := hgNow(ctx, tx)
	if err != nil {
		return err
	}
	sub, err := hgLockSubscription(ctx, tx, userID)
	if err != nil {
		return err
	}
	current := sub.HGEffectiveType(now)
	if current != model.MembershipNormal && current != f.typ {
		return model.HGErrQuoteConflict
	}
	var mixed bool
	if err := tx.QueryRowContext(ctx, q.HGMembershipOtherPendingTypeSQL, userID, f.typ).Scan(&mixed); err != nil {
		return err
	}
	if mixed {
		return model.HGErrQuoteConflict
	}
	return nil
}

// HGMarkOrderPaidTx 把已冻结平台会员订单推进到待履约队列。
func HGMarkOrderPaidTx(ctx context.Context, tx *sql.Tx, orderID, userID string, paidCent int64) error {
	f, err := sLockFulfillment(ctx, tx, orderID)
	if err != nil {
		return err
	}
	if f.userID != userID || f.priceCent != paidCent || f.status != "PENDING_PAYMENT" {
		return model.HGErrQuoteConflict
	}
	result, err := tx.ExecContext(ctx, q.HGMembershipFulfillmentMarkPaidSQL, orderID)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return model.HGErrQuoteConflict
	}
	return nil
}

// HGCurrentSubscription 读取本人订阅与数据库时钟，按权威时刻判断到期。
func (s *HGSubscriptionService) HGCurrentSubscription(ctx context.Context, userID string) (model.HGSubscription, time.Time, error) {
	sub, err := s.HGSubscription(ctx, userID)
	if err != nil {
		return sub, time.Time{}, err
	}
	var now time.Time
	err = s.db.QueryRowContext(ctx, q.HGMembershipNowSQL).Scan(&now)
	return sub, now.UTC(), err
}

// HGSubscription 读取当前付费订阅。尚未购买的用户返回 normal 状态，绝不根据快照 status 判断生效。
func (s *HGSubscriptionService) HGSubscription(ctx context.Context, userID string) (model.HGSubscription, error) {
	return hgReadSubscription(ctx, s.db, userID)
}

type hgSubQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func hgReadSubscription(ctx context.Context, db hgSubQuerier, userID string) (model.HGSubscription, error) {
	return hgScanSubscription(db.QueryRowContext(ctx, q.HGMembershipSubReadSQL, userID), userID)
}

func hgScanSubscription(row interface{ Scan(...any) error }, fallbackUser string) (model.HGSubscription, error) {
	sub := model.HGSubscription{UserID: fallbackUser, Type: model.MembershipNormal, Status: "normal",
		EffectiveAt: time.Unix(0, 0).UTC(), ExpireAt: time.Unix(0, 0).UTC()}
	err := row.Scan(&sub.UserID, &sub.Type, &sub.Status, &sub.EffectiveAt, &sub.ExpireAt, &sub.PaidCent, &sub.PaidDays, &sub.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return sub, nil
	}
	sub.EffectiveAt, sub.ExpireAt = sub.EffectiveAt.UTC(), sub.ExpireAt.UTC()
	return sub, err
}

// HGRecordsPage 返回用户最近 20 条付费会员开通/续期/升级/撤销流水。
func (s *HGSubscriptionService) HGRecordsPage(ctx context.Context, userID string, before uint64) ([]model.HGSubscriptionLedger, uint64, error) {
	query := q.HGMembershipSubLedgerPageSQL
	args := []any{userID}
	if before != 0 {
		query += q.HGMembershipSubLedgerBeforeSQL
		args = append(args, before)
	}
	rows, err := s.db.QueryContext(ctx, query+q.HGMembershipSubLedgerOrderSQL, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := make([]model.HGSubscriptionLedger, 0, 21)
	for rows.Next() {
		var item model.HGSubscriptionLedger
		if err := rows.Scan(&item.ID, &item.OrderID, &item.ChangeType, &item.Type, &item.Days, &item.AmountCent,
			&item.EffectiveAt, &item.ExpireAt, &item.Version, &item.CreatedAt); err != nil {
			return nil, 0, err
		}
		item.EffectiveAt, item.ExpireAt, item.CreatedAt = item.EffectiveAt.UTC(), item.ExpireAt.UTC(), item.CreatedAt.UTC()
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if len(items) > 20 {
		items = items[:20]
		return items, items[len(items)-1].ID, nil
	}
	return items, 0, nil
}

func hgNow(ctx context.Context, tx *sql.Tx) (time.Time, error) {
	var now time.Time
	err := tx.QueryRowContext(ctx, q.HGMembershipNowSQL).Scan(&now)
	return now.UTC(), err
}

func hgLockUserRow(ctx context.Context, tx *sql.Tx, userID string) error {
	var user string
	err := tx.QueryRowContext(ctx, q.HGMembershipUserLockSQL, userID).Scan(&user)
	return err
}

func hgLockOrderRow(ctx context.Context, tx *sql.Tx, orderID string) error {
	var user string
	return tx.QueryRowContext(ctx, q.HGMembershipOrderFulfillmentLockSQL, orderID).Scan(&user)
}

// HGFulfillOrder 开通一张已付款的平台会员卡订单。同一订单并发或重复执行 100 次也只增加一次时长。
func (s *HGSubscriptionService) HGFulfillOrder(ctx context.Context, orderID string) error {
	err := s.hgRetryTx(ctx, func(tx *sql.Tx) error {
		// 锁序与退款保持一致：commerce_order -> users -> membership_order_fulfillment -> subscription。
		if err := hgLockOrderRow(ctx, tx, orderID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return HGErrOrderNotFound
			}
			return err
		}
		var userID string
		if err := tx.QueryRowContext(ctx, q.HGMembershipFulfillmentUserSQL, orderID).Scan(&userID); err != nil {
			return err
		}
		if err := hgLockUserRow(ctx, tx, userID); err != nil {
			return err
		}
		f, err := s.hgLockFulfillment(ctx, tx, orderID)
		if err != nil {
			return err
		}
		if f.status == "COMPLETED" || f.status == "REVOKED" || f.status == "CLOSED" || f.status == "PENDING_PAYMENT" {
			return nil
		}
		return s.hgApplyFulfillmentTx(ctx, tx, f)
	})
	if err != nil && ctx.Err() == nil && !errors.Is(err, HGErrOrderNotFound) {
		// 记录失败退避，避免不可恢复冲突每轮重试；付款事实不受影响，后续继续补偿。
		if _, markErr := s.db.ExecContext(ctx, q.HGMembershipFulfillmentFailBackoffSQL, "FULFILLMENT_RETRY", orderID); markErr != nil {
			return errors.Join(err, markErr)
		}
	}
	return err
}

func (s *HGSubscriptionService) hgApplyFulfillmentTx(ctx context.Context, tx *sql.Tx, f hgFulfillmentRow) error {
	var paidStatus uint8
	if err := tx.QueryRowContext(ctx, q.HGMembershipPaymentStatusReadSQL, f.orderID, f.userID, f.priceCent).Scan(&paidStatus); err != nil {
		return err
	}
	if paidStatus != 2 {
		return errors.New("会员订单尚未支付，不能履约")
	}
	sub, err := hgLockSubscription(ctx, tx, f.userID)
	if err != nil {
		return err
	}
	now, err := hgNow(ctx, tx)
	if err != nil {
		return err
	}
	current := sub.HGEffectiveType(now)
	if current != model.MembershipNormal && current != f.typ {
		return model.HGErrQuoteConflict
	}
	base, effective := now, now
	changeType := "ACTIVATE"
	if current == f.typ {
		base, effective = sub.ExpireAt, sub.EffectiveAt
		changeType = "RENEW"
	}
	newExpire := base.Add(time.Duration(f.days) * 24 * time.Hour)
	if _, err := tx.ExecContext(ctx, q.HGMembershipSubUpsertSQL, f.userID, f.typ, "active", effective, newExpire, f.priceCent, f.days, sub.Version+1); err != nil {
		return err
	}
	newVersion := sub.Version + 1
	if _, err := tx.ExecContext(ctx, q.HGMembershipSubLedgerInsertSQL, f.userID, f.orderID, f.itemID, f.fulfillmentKey,
		changeType, f.typ, f.days, f.priceCent, effective, newExpire, newVersion); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, q.HGMembershipFulfillmentCompleteSQL, f.orderID); err != nil {
		return err
	}
	return s.outbox.SaveTx(ctx, tx, hgevent.HGSubscriptionChanged{EventMeta: events.NewEventMeta(ctx),
		UserID: f.userID, OrderID: f.orderID, ChangeType: changeType, MembershipType: f.typ,
		EffectiveAt: effective, ExpireAt: newExpire, SubscriptionVer: newVersion})
}

// HGRevokeOrderTx 由已锁定 commerce_order 且刚提交原路退款的交易事务调用，同事务撤销对应会员时长。
func HGRevokeOrderTx(ctx context.Context, tx *sql.Tx, box *outbox.Repository, orderID string, refundCent int64) error {
	if box == nil {
		return errors.New("会员退款撤销缺少 Outbox")
	}
	var userID string
	if err := tx.QueryRowContext(ctx, q.HGMembershipFulfillmentUserSQL, orderID).Scan(&userID); err != nil {
		return err
	}
	if err := hgLockUserRow(ctx, tx, userID); err != nil {
		return err
	}
	f, err := sLockFulfillment(ctx, tx, orderID)
	if err != nil {
		return err
	}
	if refundCent != f.priceCent {
		return model.HGErrQuoteConflict
	}
	var revokeLedger uint64
	err = tx.QueryRowContext(ctx, q.HGMembershipSubRevokeExistsSQL, orderID).Scan(&revokeLedger)
	if err == nil {
		_, err = tx.ExecContext(ctx, q.HGMembershipFulfillmentRevokeSQL, orderID)
		return err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	var activation model.HGSubscriptionLedger
	activationErr := tx.QueryRowContext(ctx, q.HGMembershipSubLedgerByOrderSQL, orderID).
		Scan(&activation.Type, &activation.Days, &activation.EffectiveAt, &activation.ExpireAt)
	if activationErr != nil && !errors.Is(activationErr, sql.ErrNoRows) {
		return activationErr
	}
	sub, err := hgLockSubscription(ctx, tx, userID)
	if err != nil {
		return err
	}
	now, err := hgNow(ctx, tx)
	if err != nil {
		return err
	}
	var revokeDays int64
	newType, newStatus, newEffective, newExpire := sub.Type, sub.Status, sub.EffectiveAt, sub.ExpireAt
	if activationErr == nil && sub.HGEffectiveType(now) == activation.Type && sub.EffectiveAt.Equal(activation.EffectiveAt) && activation.ExpireAt.After(now) {
		// 只撤销原周期中尚未用完的整天权益。已过期的旧订单不会扣减新周期。
		const day = 24 * time.Hour
		unused := activation.ExpireAt.Sub(now)
		unusedDays := int64((unused-time.Nanosecond)/day) + 1
		revokeDays = -min(activation.Days, unusedDays)
		newExpire = sub.ExpireAt.Add(time.Duration(revokeDays) * day)
		if !newExpire.After(now) {
			newExpire, newType, newStatus, newEffective = now, model.MembershipNormal, "expired", now
		}
	}
	if _, err := tx.ExecContext(ctx, q.HGMembershipSubUpsertSQL, userID, newType, newStatus, newEffective, newExpire, sub.PaidCent, sub.PaidDays, sub.Version+1); err != nil {
		return err
	}
	sub.Version++
	fKey := orderID + ":membership_revoke"
	if _, err := tx.ExecContext(ctx, q.HGMembershipSubLedgerInsertSQL, userID, orderID, f.itemID, fKey,
		"REVOKE", f.typ, revokeDays, -refundCent, newEffective, newExpire, sub.Version); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, q.HGMembershipFulfillmentRevokeSQL, orderID); err != nil {
		return err
	}
	effectiveType := sub.HGEffectiveType(now)
	if newStatus == "expired" {
		effectiveType = model.MembershipNormal
	}
	return box.SaveTx(ctx, tx, hgevent.HGSubscriptionChanged{EventMeta: events.NewEventMeta(ctx),
		UserID: userID, OrderID: orderID, ChangeType: "REVOKE", MembershipType: effectiveType,
		EffectiveAt: newEffective, ExpireAt: newExpire, SubscriptionVer: sub.Version})
}

type hgFulfillmentRow struct {
	orderID, itemID, fulfillmentKey, userID, planCode string
	planVersion                                       uint64
	typ                                               string
	days, priceCent                                   int64
	quoteKind, status                                 string
	attempts                                          uint16
	nextAttemptAt                                     time.Time
	failureCode                                       string
	completedAt                                       sql.NullTime
	createdAt, updatedAt                              time.Time
}

func (f *hgFulfillmentRow) scan(row interface{ Scan(...any) error }) error {
	return row.Scan(&f.orderID, &f.itemID, &f.fulfillmentKey, &f.userID, &f.planCode, &f.planVersion, &f.typ,
		&f.days, &f.priceCent, &f.quoteKind, &f.status, &f.attempts, &f.nextAttemptAt, &f.failureCode, &f.completedAt, &f.createdAt, &f.updatedAt)
}

func (s *HGSubscriptionService) hgLockFulfillment(ctx context.Context, tx *sql.Tx, orderID string) (hgFulfillmentRow, error) {
	return sLockFulfillment(ctx, tx, orderID)
}

func sLockFulfillment(ctx context.Context, tx *sql.Tx, orderID string) (hgFulfillmentRow, error) {
	var f hgFulfillmentRow
	err := f.scan(tx.QueryRowContext(ctx, q.HGMembershipFulfillmentLockSQL, orderID))
	return f, err
}

func hgLockSubscription(ctx context.Context, tx *sql.Tx, userID string) (model.HGSubscription, error) {
	return hgScanSubscription(tx.QueryRowContext(ctx, q.HGMembershipSubLockSQL, userID), userID)
}

func (s *HGSubscriptionService) hgRetryTx(ctx context.Context, fn func(*sql.Tx) error) error {
	for attempt := 0; ; attempt++ {
		tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		if err != nil {
			return err
		}
		err = fn(tx)
		if err != nil {
			_ = tx.Rollback()
		} else {
			err = tx.Commit()
		}
		if err == nil {
			return nil
		}
		var mysqlErr *mysql.MySQLError
		if !errors.As(err, &mysqlErr) || (mysqlErr.Number != 1205 && mysqlErr.Number != 1213) || attempt >= 2 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(attempt+1) * 20 * time.Millisecond):
		}
	}
}

// HGExpireDue 处理已到期订阅快照。权益生效始终由 HGIsMembershipActive 决定，本任务只收敛展示状态和发送到期事件。
func (s *HGSubscriptionService) HGExpireDue(ctx context.Context) (int, error) {
	rows, err := s.db.QueryContext(ctx, q.HGMembershipExpireBatchSQL)
	if err != nil {
		return 0, err
	}
	type expiredRow struct {
		user string
		ver  uint64
	}
	var batch []expiredRow
	for rows.Next() {
		var item expiredRow
		if err := rows.Scan(&item.user, &item.ver); err != nil {
			rows.Close()
			return 0, err
		}
		batch = append(batch, item)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	changed := 0
	for _, item := range batch {
		err := s.hgRetryTx(ctx, func(tx *sql.Tx) error {
			if err := hgLockUserRow(ctx, tx, item.user); err != nil {
				return err
			}
			sub, err := hgScanSubscription(tx.QueryRowContext(ctx, q.HGMembershipSubLockSQL, item.user), item.user)
			if err != nil || sub.Status != "active" || sub.Version != item.ver {
				return err
			}
			now, err := hgNow(ctx, tx)
			if err != nil || now.Before(sub.ExpireAt) {
				return err
			}
			result, err := tx.ExecContext(ctx, q.HGMembershipExpireRowSQL, item.user, item.ver)
			if err != nil {
				return err
			}
			if n, err := result.RowsAffected(); err != nil || n != 1 {
				return nil
			}
			return s.outbox.SaveTx(ctx, tx, hgevent.HGSubscriptionChanged{EventMeta: events.NewEventMeta(ctx),
				UserID: item.user, ChangeType: "EXPIRE", MembershipType: model.MembershipNormal,
				EffectiveAt: now, ExpireAt: sub.ExpireAt, SubscriptionVer: sub.Version + 1})
		})
		if err != nil {
			return changed, err
		}
		changed++
	}
	return changed, nil
}

// HGRetryPending 批量补偿已付款未完成履约的会员订单，单次最多 20 笔。
func (s *HGSubscriptionService) HGRetryPending(ctx context.Context) (int, error) {
	rows, err := s.db.QueryContext(ctx, q.HGMembershipFulfillmentQueueSQL)
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	done := 0
	var batchErr error
	for _, id := range ids {
		if err := s.HGFulfillOrder(ctx, id); err != nil {
			batchErr = errors.Join(batchErr, err)
			continue // 保留待重试状态，由下一轮有界调度继续处理。
		}
		done++
	}
	return done, batchErr
}
