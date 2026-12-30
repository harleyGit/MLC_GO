package commerce

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"hash/fnv"
	"strconv"
	"time"

	hgevent "MLC_GO/internal/events/membership"
	memberrepo "MLC_GO/internal/modules/membership/repository"
	"MLC_GO/internal/modules/trade"
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"MLC_GO/internal/response/hgerrors"
)

type hgSimSettlementView struct {
	ID        string             `json:"settlementId"`        // 本店结算标识，与订单一对一。
	OrderID   string             `json:"orderId"`             // 来源已确认收货订单。
	ShopID    string             `json:"shopId"`              // 成交时确定的店铺业务 ID。
	Gross     int64              `json:"grossMinor,string"`   // 实付模拟人民币分。
	Refund    int64              `json:"refundMinor,string"`  // 已退模拟人民币分。
	Net       int64              `json:"netMinor,string"`     // 店铺净入账模拟人民币分。
	Status    trade.HGTradeState `json:"status"`              // ELIGIBLE、SETTLED 或 CANCELLED。
	DueAt     time.Time          `json:"dueAt"`               // 最早可结算 UTC 时间。
	SettledAt *time.Time         `json:"settledAt,omitempty"` // 账本转移完成时间，未转移为空。
}

type hgSimSettlementPage struct {
	Items      []hgSimSettlementView `json:"items"`      // 当前店铺最多 50 条。
	NextCursor string                `json:"nextCursor"` // 仅同店铺及同主体可用，空表示结束。
}

// HGConfigureSimReceiptPolicy 在启动期配置两段独立秒数；已持久化的时间不会被重置。
func (s *HGSimTradeStore) HGConfigureSimReceiptPolicy(autoConfirm, settleDelay string) error {
	if autoConfirm != "" {
		seconds, err := strconv.ParseUint(autoConfirm, 10, 32)
		if err != nil || seconds < 1 || seconds > 30*86400 {
			return errors.New("模拟自动确认应为 1 至 2592000 秒")
		}
		s.receiptAfter = time.Duration(seconds) * time.Second
	}
	if settleDelay != "" {
		seconds, err := strconv.ParseUint(settleDelay, 10, 32)
		if err != nil || seconds > 7*86400 {
			return errors.New("模拟结算延迟应为 0 至 604800 秒")
		}
		s.settlementDelay = time.Duration(seconds) * time.Second
	}
	return nil
}

// hgSimConfirmReceipt 由本人和到期任务共用，先锁订单再验证当前有效包裹；重复确认只读原终态。
func (s *HGSimTradeStore) hgSimConfirmReceipt(ctx context.Context, buyer, id string, version uint64, automatic bool) error {
	if !hgID(id) || !automatic && (buyer == "" || version == 0) {
		return hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	return s.hgTransact(ctx, func(tx *sql.Tx) error {
		row, err := hgSimLockOrder(ctx, tx, buyer, id)
		if err != nil || row.Status == trade.HGSimCompleted {
			return err
		}
		if row.Status != trade.HGSimDelivered || row.PaymentStatus != trade.HGSimPaid || row.shipment == "" {
			return hgerrors.New(hgerrors.HGMallOrderNotDelivered)
		}
		f, err := hgSimLoadFulfillment(ctx, tx, row)
		if err != nil {
			return err
		}
		if f.blocked {
			return hgerrors.New(hgerrors.HGMallAfterSaleBlocked)
		}
		if automatic {
			if !f.receiptDue.Valid || f.receiptDue.Time.After(row.ServerNow) {
				return hgerrors.New(hgerrors.HGMallOrderStatusConflict)
			}
		} else if version != row.Version {
			return hgerrors.New(hgerrors.HGMallOrderStatusConflict)
		}
		shipment, err := hgSimReadShipment(ctx, tx, row.shipment)
		if err != nil {
			return err
		}
		if shipment.order != id || shipment.stage != 4 || !f.delivered.Valid || !shipment.lastAt.Valid ||
			!f.delivered.Time.Equal(shipment.lastAt.Time) || !trade.HGSimMayConfirmReceipt(row.Status, f.state, f.blocked) {
			return hgerrors.New(hgerrors.HGMallOrderNotDelivered)
		}
		if err = hgExactlyOne(tx.ExecContext(ctx, q.HGSimReceiptConfirmedSQL, row.ServerNow, id)); err != nil {
			return err
		}
		if err = hgExactlyOne(tx.ExecContext(ctx, q.HGSimCommerceCompletedSQL, id)); err != nil {
			return err
		}
		if err = hgExactlyOne(tx.ExecContext(ctx, q.HGSimTradeCompletedSQL, row.ServerNow, id)); err != nil {
			return err
		}
		due := row.ServerNow.Add(s.settlementDelay)
		if _, err = tx.ExecContext(ctx, q.HGSimSettlementCreateSQL, util.GenerateBusinessID("SIMSETTLE"), id, row.ShopID,
			row.AmountMinor, row.RefundedMinor, row.AmountMinor-row.RefundedMinor, due, due); err != nil {
			return err
		}
		actor := buyer
		if automatic {
			actor = "system:receipt"
		}
		if err := s.hgSimTouchOrder(ctx, tx, row, trade.HGSimCompleted, actor, id, "receipt.confirmed"); err != nil {
			return err
		}
		if s.membershipGrowth && row.AmountMinor > row.RefundedMinor && row.PaymentStatus == trade.HGSimPaid {
			return memberrepo.HGRecordOrderCompletedTx(ctx, tx, s.outbox, s.membershipGrowthRepo, s.membershipZone, hgevent.HGOrderGrowthChanged{
				UserID: row.owner, OrderID: id, OrderVersion: row.Version + 1, CompletedAt: row.ServerNow, OccurredAt: row.ServerNow,
				CompletionCent: uint64(row.AmountMinor - row.RefundedMinor), NetCent: uint64(row.AmountMinor - row.RefundedMinor),
			})
		}
		return nil
	})
}

func hgSimScanSettlement(row interface{ Scan(...any) error }) (hgSimSettlementView, error) {
	var view hgSimSettlementView
	var paid sql.NullTime
	err := row.Scan(&view.ID, &view.OrderID, &view.ShopID, &view.Gross, &view.Refund, &view.Net, &view.Status, &view.DueAt, &paid)
	if paid.Valid {
		view.SettledAt = &paid.Time
	}
	return view, err
}

// hgSimShopSettlementAccount 把同店铺结算均匀记入 64 个独立模拟余额，避免店铺账户单热点。
func hgSimShopSettlementAccount(shop, order string) string {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(order))
	return fmt.Sprintf("%s:%02d", shop, hash.Sum32()%64)
}

// hgSimSettleOrder 只对已确认且未冻结的订单拨款；退款也持有同一订单锁。
func (s *HGSimTradeStore) hgSimSettleOrder(ctx context.Context, id string) error {
	blocked := false
	err := s.hgTransact(ctx, func(tx *sql.Tx) error {
		blocked = false
		row, err := hgSimLockOrder(ctx, tx, "", id)
		if err != nil {
			return err
		}
		view, err := hgSimScanSettlement(tx.QueryRowContext(ctx, q.HGSimSettlementReadSQL, id))
		if err != nil || view.Status != trade.HGSimEligible {
			return err
		}
		if row.refundBlocked {
			return hgerrors.New(hgerrors.HGMallAfterSaleBlocked)
		}
		if row.Status != trade.HGSimCompleted || row.PaymentStatus != trade.HGSimPaid || view.DueAt.After(row.ServerNow) ||
			view.ShopID != row.ShopID || view.Gross != row.AmountMinor || view.Net <= 0 {
			return hgerrors.New(hgerrors.HGMallOrderStatusConflict)
		}
		reason, err := hgSimAuditOrderReason(ctx, tx, id)
		if err != nil {
			return err
		}
		if reason != "" {
			// 持有同一订单锁，独立持久化阻断证据；本事务不产生任何拨款。
			blocked = true
			return hgSimSaveFinding(ctx, tx, hgSimAuditOrder, hgSimAuditFinding{subject: id, reason: reason})
		}
		if err := tx.QueryRowContext(ctx, q.HGSimAuditOpenOrderSQL, id).Scan(&blocked); err != nil || blocked {
			return err // 等待对账从主库复核恢复，再自动重试原结算。
		}
		var escrow, originalAccount string
		var balance int64
		err = tx.QueryRowContext(ctx, q.HGSimPaymentLedgerAccountsSQL, row.OrderID, row.owner, row.PaymentID, row.AmountMinor).
			Scan(&escrow, &balance, &originalAccount)
		if errors.Is(err, sql.ErrNoRows) || err == nil && balance != view.Net {
			return hgerrors.New(hgerrors.HGMallOrderStatusConflict) // 账实不符保留待查，禁止部分拨付。
		}
		if err != nil {
			return err
		}
		account, err := hgSimEnsureAccount(ctx, tx, hgSimAccountShop, hgSimShopSettlementAccount(row.ShopID, row.OrderID))
		if err != nil {
			return err
		}
		ledger, err := hgSimPostTransfer(ctx, tx, hgSimTransfer{"SETTLEMENT", view.ID, escrow, account, view.Net})
		if err != nil {
			return err
		}
		if err = hgExactlyOne(tx.ExecContext(ctx, q.HGSimSettlementCommitSQL, ledger, view.ID, view.Net)); err != nil {
			return err
		}
		return s.hgSimTouchOrder(ctx, tx, row, row.Status, "system:settlement", view.ID, "settlement.completed")
	})
	if err == nil && blocked {
		return hgerrors.New(hgerrors.HGMallOrderStatusConflict)
	}
	return err
}

func (s *HGSimTradeStore) hgSimMerchantSettlements(ctx context.Context, actor, shop, cursor string) (hgSimSettlementPage, error) {
	page := hgSimSettlementPage{Items: make([]hgSimSettlementView, 0, 50)}
	if err := hgSimRequireShop(ctx, s.db, actor, shop); err != nil {
		return page, err
	}
	scope, before := "settlements:"+actor+":"+shop, "~"
	if cursor != "" {
		var err error
		before, err = s.hgSimCursorValue(scope, cursor)
		if err != nil || !hgID(before) {
			return page, hgerrors.New(hgerrors.HGCommonInvalidParam)
		}
	}
	rows, err := s.db.QueryContext(ctx, q.HGSimMerchantSettlementsSQL, shop, before)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		item, err := hgSimScanSettlement(rows)
		if err != nil {
			return page, err
		}
		if len(page.Items) == 50 {
			page.NextCursor = s.hgSimSignedCursor(scope, page.Items[49].ID)
			break
		}
		page.Items = append(page.Items, item)
	}
	return page, rows.Err()
}

// HGStartSimSettlementWorker 处理到期自动确认和结算；不依赖 Kafka 恰好投递或 Redis 锁。
func HGStartSimSettlementWorker(s *HGSimTradeStore) *HGExpiryWorker {
	if s == nil {
		return nil
	}
	return hgStartCommerceBatch(func(ctx context.Context) error {
		receipts := s.hgSimRunOrderQueue(ctx, q.HGSimDueReceiptsSQL, q.HGSimReceiptDeferSQL, func(ctx context.Context, id string) error {
			return s.hgSimConfirmReceipt(ctx, "", id, 0, true)
		})
		settlements := s.hgSimRunOrderQueue(ctx, q.HGSimDueSettlementsSQL, q.HGSimSettlementDeferSQL, s.hgSimSettleOrder)
		return errors.Join(receipts, settlements)
	}, 2*time.Second, "模拟交易自动确认及结算")
}

func (s *HGSimTradeStore) hgSimRunOrderQueue(ctx context.Context, query, postpone string, run func(context.Context, string) error) error {
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	ids := make([]string, 0, 12)
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	var result error
	for _, id := range ids {
		if err = ctx.Err(); err != nil {
			return errors.Join(result, err)
		}
		if err = run(ctx, id); err != nil {
			_, deferErr := s.db.ExecContext(ctx, postpone, id)
			if hgerrors.Resolve(err).Code == hgerrors.HGMallAfterSaleBlocked {
				err = nil // 暂停是预期的售后门禁，稍后重新核验而不占满当前页。
			}
			result = errors.Join(result, err, deferErr)
		}
	}
	return result
}
