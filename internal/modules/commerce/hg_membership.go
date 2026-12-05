package commerce

import (
	config "MLC_GO/internal/pkg/config"
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"MLC_GO/internal/response/hgerrors"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

const (
	hgMaxMembershipPlans    = 50 // 单店方案总量，店铺锁下检查。
	hgMaxMembershipVersions = 20 // 每方案版本总量，已绑定 SKU 及履约继续固定原版本。
)

var ErrHGMembershipPlan = errors.New("会员 SKU 必须绑定本店有效的权益版本")

// HGMemberPlan 是商家可销售的固定权益定义；店铺由服务端确定。
type HGMemberPlan struct {
	ID              string `json:"planId"`          // 方案业务 ID，空为创建。
	Version         uint32 `json:"version"`         // 读响应为版本号，写入时为并发检查基线。
	Name            string `json:"name"`            // 可读名称，1–96 字符。
	Level           string `json:"level"`           // 会员等级编码，最长 32 位 ASCII。
	DurationDays    int    `json:"durationDays"`    // 有效天数，1–3660。
	DiscountBPS     int64  `json:"discountBps"`     // 实付比例基点，5000–10000。
	DiscountCapCent int64  `json:"discountCapCent"` // 单订单优惠上限，人民币分；0 表示不设附加限制。
}

// HGMembershipGrant 是用户本人的隔离模拟权益，不能作为 IAM 绑定或正式支付凭证。
type HGMembershipGrant struct {
	OrderID     string    `json:"orderId"`     // 对应本人已支付的模拟会员订单。
	MerchantID  string    `json:"merchantId"`  // 当前权益可用的商家。
	Level       string    `json:"level"`       // 同等级可顺延，不自动升级。
	DiscountBPS int64     `json:"discountBps"` // 折扣基点。
	StartsAt    time.Time `json:"startsAt"`    // 开始生效，UTC 毫秒。
	EndsAt      time.Time `json:"endsAt"`      // 到期，UTC 毫秒。
	Revoked     bool      `json:"revoked"`     // 退款后撤销。
}

func hgMembershipError() error {
	return hgerrors.Wrap(hgerrors.HGMallMembershipPlanInvalid, ErrHGMembershipPlan)
}

// HGPlans 返回本人店铺的每个方案最新版本，旧 SKU 仍可继续使用已绑定版本。
func (s *HGService) HGPlans(ctx context.Context, user string) ([]HGMemberPlan, error) {
	var merchant string
	if err := s.repo.db.QueryRowContext(ctx, q.HGCommerceMerchantSQL, user).Scan(&merchant); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrHGMerchantRequired
		}
		return nil, err
	}
	rows, err := s.repo.db.QueryContext(ctx, q.HGCommercePlansSQL, merchant)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]HGMemberPlan, 0, 8)
	for rows.Next() {
		if len(items) >= hgMaxMembershipPlans {
			return nil, ErrHGConflict
		}
		var item HGMemberPlan
		if err = rows.Scan(&item.ID, &item.Version, &item.Name, &item.Level, &item.DurationDays, &item.DiscountBPS, &item.DiscountCapCent); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// HGSavePlan 为店铺建立方案或保存下一版，已绑定的定义不能原位改写。
func (s *HGService) HGSavePlan(ctx context.Context, user string, item HGMemberPlan) (HGMemberPlan, error) {
	if user == "" || !hgText(item.Name, 96, true) || !hgID(item.Level) || len(item.Level) > 32 ||
		item.DurationDays < 1 || item.DurationDays > 3660 || item.DiscountBPS < 5000 || item.DiscountBPS > 10000 ||
		item.DiscountCapCent < 0 || item.DiscountCapCent > 1000000000 || (item.ID == "" && item.Version != 0) ||
		(item.ID != "" && (!hgID(item.ID) || item.Version == 0)) {
		return HGMemberPlan{}, hgMembershipError()
	}
	tx, err := s.repo.db.BeginTx(ctx, nil)
	if err != nil {
		return HGMemberPlan{}, err
	}
	defer tx.Rollback()
	merchant, err := s.repo.hgMerchant(ctx, tx, user)
	if err != nil {
		return HGMemberPlan{}, err
	}
	if item.ID == "" {
		var count int
		if err = tx.QueryRowContext(ctx, q.HGCommercePlanCountSQL, merchant).Scan(&count); err != nil {
			return HGMemberPlan{}, err
		}
		if count >= hgMaxMembershipPlans {
			return HGMemberPlan{}, ErrHGConflict
		}
		item.ID = util.GenerateBusinessID("CMPLAN")
	} else {
		var previous uint32
		if err = tx.QueryRowContext(ctx, q.HGCommercePlanVersionSQL, merchant, item.ID).Scan(&previous); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return HGMemberPlan{}, ErrHGForbidden
			}
			return HGMemberPlan{}, err
		}
		if previous != item.Version || previous >= hgMaxMembershipVersions {
			return HGMemberPlan{}, ErrHGConflict
		}
	}
	item.Version++
	if _, err = tx.ExecContext(ctx, q.HGCommercePlanInsertSQL, item.ID, item.Version, merchant, item.Name, item.Level, item.DurationDays, item.DiscountBPS, item.DiscountCapCent); err != nil {
		return HGMemberPlan{}, hgDBError(err)
	}
	return item, tx.Commit()
}

func hgValidatePlans(ctx context.Context, tx *sql.Tx, merchant string, items []hgSKURevision) error {
	raw, err := json.Marshal(items)
	if err != nil {
		return err
	}
	var count int
	if err = tx.QueryRowContext(ctx, q.HGCommerceValidatePlansSQL, raw, merchant).Scan(&count); err != nil {
		return err
	}
	if count != len(items) {
		return hgMembershipError()
	}
	return nil
}

func hgLockBuyer(ctx context.Context, tx *sql.Tx, user string) error {
	var id string
	err := tx.QueryRowContext(ctx, q.HGCommerceBuyerLockSQL, user).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrHGForbidden
	}
	return err
}

// hgApplyMembershipDiscount 在服务端重读当前权益，会员卡本身不参与会员折扣。
func hgApplyMembershipDiscount(ctx context.Context, db hgTemplateQuerier, user string, quote *HGOrderQuote, lock bool) error {
	if !config.IsCommerceDebugTradingEnabled() {
		return ErrHGPaymentUnavailable
	}
	query := q.HGCommerceActiveGrantSQL
	if lock {
		query = q.HGCommerceActiveGrantLockSQL
	}
	var id string
	var bps, capCent int64
	err := db.QueryRowContext(ctx, query, user, quote.MerchantID).Scan(&id, &bps, &capCent)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	amount := hgMembershipDiscount(quote.TotalCent, bps, capCent)
	if amount > 0 {
		quote.TotalCent -= amount
		quote.MembershipDiscountCent, quote.membershipGrantID = amount, id
	}
	return nil
}

func hgMembershipDiscount(total, bps, capCent int64) int64 {
	discount := total * (10000 - bps) / 10000
	if capCent != 0 {
		discount = min(discount, capCent)
	}
	return max(0, min(discount, total-1))
}

func hgReadOrderPlan(ctx context.Context, tx *sql.Tx, order string) (HGMemberPlan, bool, error) {
	var plan HGMemberPlan
	err := tx.QueryRowContext(ctx, q.HGCommerceMembershipOrderReadSQL, order).
		Scan(&plan.ID, &plan.Version, &plan.Level, &plan.DurationDays, &plan.DiscountBPS, &plan.DiscountCapCent)
	if errors.Is(err, sql.ErrNoRows) {
		return plan, false, nil
	}
	return plan, err == nil, err
}

// hgGrantMembershipTx 在同一已验签模拟支付事务内开通或续期；订单主键防止重复发放。
func hgGrantMembershipTx(ctx context.Context, tx *sql.Tx, order, user, merchant string) error {
	plan, isMember, err := hgReadOrderPlan(ctx, tx, order)
	if err != nil || !isMember {
		return err
	}
	if err = hgLockBuyer(ctx, tx, user); err != nil {
		return err
	}
	start := time.Now().UTC().Truncate(time.Millisecond)
	var until time.Time
	err = tx.QueryRowContext(ctx, q.HGCommerceGrantTailSQL, user, merchant, plan.Level).Scan(&until)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if until.After(start) {
		start = until
	}
	_, err = tx.ExecContext(ctx, q.HGCommerceGrantInsertSQL, order, user, merchant, plan.Level, start, start.AddDate(0, 0, plan.DurationDays), plan.DiscountBPS, plan.DiscountCapCent)
	return hgDBError(err)
}

// hgRevokeMembershipTx 防止退款使已成交折扣或后续续期失去合法依据。
func hgRevokeMembershipTx(ctx context.Context, tx *sql.Tx, order, user, merchant string) error {
	_, isMember, err := hgReadOrderPlan(ctx, tx, order)
	if err != nil || !isMember {
		return err
	}
	if err = hgLockBuyer(ctx, tx, user); err != nil {
		return err
	}
	var revoked bool
	var level string
	var until time.Time
	if err = tx.QueryRowContext(ctx, q.HGCommerceGrantRefundLockSQL, order).Scan(&revoked, &level, &until); err != nil {
		return err
	}
	var used int
	err = tx.QueryRowContext(ctx, q.HGCommerceGrantUsedSQL, order).Scan(&used)
	if err == nil {
		return ErrHGConflict
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var renewed bool
	if err = tx.QueryRowContext(ctx, q.HGCommerceGrantLaterSQL, user, merchant, level, until, order).Scan(&renewed); err != nil {
		return err
	}
	if revoked || renewed {
		return ErrHGConflict
	}
	return hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceGrantRefundSQL, order))
}

// HGMemberships 返回本人最近的权益，只在现有隔离交易开关启用时使用。
func (s *HGOrderStore) HGMemberships(ctx context.Context, user string) ([]HGMembershipGrant, error) {
	if !config.IsCommerceDebugTradingEnabled() {
		return nil, ErrHGPaymentUnavailable
	}
	if user == "" {
		return nil, ErrHGForbidden
	}
	rows, err := s.db.QueryContext(ctx, q.HGCommerceMyGrantsSQL, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]HGMembershipGrant, 0, 8)
	for rows.Next() {
		var item HGMembershipGrant
		if err = rows.Scan(&item.OrderID, &item.MerchantID, &item.Level, &item.DiscountBPS, &item.StartsAt, &item.EndsAt, &item.Revoked); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
