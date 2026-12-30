package commerce

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"

	hgevent "MLC_GO/internal/events/membership"
	memberrepo "MLC_GO/internal/modules/membership/repository"
	membersvc "MLC_GO/internal/modules/membership/service"
	"MLC_GO/internal/modules/trade"
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"MLC_GO/internal/response/hgerrors"
)

// HGStartSimRefundWorker 仅领取已由本店核准的模拟退款；失败保留同一售后 ID 重试。
func HGStartSimRefundWorker(s *HGSimTradeStore) *HGExpiryWorker {
	if s == nil {
		return nil
	}
	return hgStartCommerceBatch(func(ctx context.Context) error {
		return s.hgSimRunOrderQueue(ctx, q.HGSimDueRefundsSQL, q.HGSimRefundDeferSQL, s.hgSimRefundOrder)
	}, 2*time.Second, "模拟售后退款")
}

func (s *HGSimTradeStore) hgSimRefundOrder(ctx context.Context, id string) error {
	initial, err := hgSimScanSale(s.db.QueryRowContext(ctx, q.HGSimSaleReadSQL, id))
	if err != nil || initial.Status != trade.HGSimRefundPending {
		return err
	}
	return s.hgTransact(ctx, func(tx *sql.Tx) error {
		row, err := hgSimLockOrder(ctx, tx, "", initial.OrderID)
		if err != nil {
			return err
		}
		sale, err := hgSimScanSale(tx.QueryRowContext(ctx, q.HGSimSaleReadSQL, id))
		if err != nil || sale.Status != trade.HGSimRefundPending {
			return err
		}
		if row.AfterSaleID != id || !row.refundBlocked && !row.MembershipCard || row.PaymentStatus != trade.HGSimPaid {
			return hgerrors.New(hgerrors.HGMallOrderStatusConflict)
		}
		if row.SettlementStatus == trade.HGSimSettled {
			return s.hgSimRefundManual(ctx, tx, row, sale, "SETTLEMENT_FUNDED")
		}
		amount, err := hgSimRefundAmount(row, sale.Quantity)
		if err != nil || amount != sale.Amount || sale.RequiresReturn && !hgID(sale.ProofRef) ||
			!sale.RequiresReturn && (row.Status != trade.HGSimPaid || row.shipment != "") {
			return s.hgSimRefundManual(ctx, tx, row, sale, "REFUND_FACT_MISMATCH")
		}
		var escrow, original string
		var balance int64
		err = tx.QueryRowContext(ctx, q.HGSimPaymentLedgerAccountsSQL, row.OrderID, row.owner, row.PaymentID, row.AmountMinor).
			Scan(&escrow, &balance, &original)
		if errors.Is(err, sql.ErrNoRows) || err == nil && (balance < amount || balance != row.AmountMinor-row.RefundedMinor) {
			return s.hgSimRefundManual(ctx, tx, row, sale, "ESCROW_MISMATCH")
		}
		if err != nil {
			return err
		}
		return s.hgSimCommitRefund(ctx, tx, row, sale, escrow, original)
	})
}

func (s *HGSimTradeStore) hgSimRefundManual(ctx context.Context, tx *sql.Tx, row hgSimOrderRow, sale hgSimAfterSaleView, cause string) error {
	if err := hgExactlyOne(tx.ExecContext(ctx, q.HGSimSaleManualSQL, cause, sale.ID, sale.Version)); err != nil {
		return err
	}
	return s.hgSimSaleOrderChange(ctx, tx, row, sale.ID, hgSimSaleManual, "system:refund", sale.ID, "after_sale.manual_review")
}

// hgSimCommitRefund 保持订单→预占→库存→账户的锁序，款项、退款单和可售回补一次提交。
func (s *HGSimTradeStore) hgSimCommitRefund(ctx context.Context, tx *sql.Tx, row hgSimOrderRow, sale hgSimAfterSaleView, escrow, original string) error {
	var reservedQty uint32
	var reservationState uint8
	err := tx.QueryRowContext(ctx, q.HGSimRefundReservationLockSQL, row.OrderID, row.ProductID, row.skuCode).Scan(&reservationState, &reservedQty)
	if errors.Is(err, sql.ErrNoRows) || err == nil && (reservationState != 3 || reservedQty != row.Quantity) {
		return s.hgSimRefundManual(ctx, tx, row, sale, "RESERVATION_MISMATCH")
	}
	if err != nil {
		return err
	}
	full := sale.Quantity == row.RemainingQuantity
	var soldChanged int64
	result, err := tx.ExecContext(ctx, q.HGCommerceCheckoutRestockSQL, sale.Quantity, sale.Quantity, row.ProductID, row.skuCode, sale.Quantity)
	if err == nil {
		soldChanged, err = result.RowsAffected()
	}
	if err != nil {
		return err
	}
	if soldChanged == 0 {
		return s.hgSimRefundManual(ctx, tx, row, sale, "INVENTORY_MISMATCH")
	}
	if full {
		if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCheckoutRestockReservationSQL, row.OrderID)); err != nil {
			return err
		}
	}
	refundID := util.GenerateBusinessID("SIMREFUND")
	ledger, err := hgSimPostTransfer(ctx, tx, hgSimTransfer{"REFUND", refundID, escrow, original, sale.Amount})
	if err != nil {
		return err
	}
	hash := hgSimHash(sale.ID)
	if _, err = tx.ExecContext(ctx, q.HGCommerceSimRefundCreateSQL, refundID, row.OrderID, row.PaymentID, row.owner,
		"SIMREF_"+sale.ID, hex.EncodeToString(hash[:]), sale.Amount, "模拟售后原路退款"); err != nil {
		return err
	}
	if err = hgExactlyOne(tx.ExecContext(ctx, q.HGSimRefundDoneSQL, refundID, ledger, sale.ID, sale.Version)); err != nil {
		return err
	}
	if err = hgExactlyOne(tx.ExecContext(ctx, q.HGSimRefundOrderTotalsSQL, sale.Quantity, sale.Amount, row.OrderID, sale.ID, row.Version)); err != nil {
		return err
	}
	if err = s.hgSimReleaseSaleHold(ctx, tx, row); err != nil {
		return err
	}
	next := row.Status
	if row.Status == trade.HGSimCompleted {
		refunded := row.RefundedMinor + sale.Amount
		status := trade.HGSimEligible
		if full {
			status = "CANCELLED"
		}
		if err = hgExactlyOne(tx.ExecContext(ctx, q.HGSimSettlementNetRefundSQL, refunded, row.AmountMinor-refunded, status,
			row.OrderID, row.AmountMinor, row.RefundedMinor)); err != nil {
			return err
		}
	} else if full {
		next = trade.HGSimRefunded
		if err = hgExactlyOne(tx.ExecContext(ctx, q.HGSimCommerceRefundedSQL, row.OrderID)); err != nil {
			return err
		}
		if err = hgExactlyOne(tx.ExecContext(ctx, q.HGSimTradeRefundedSQL, row.OrderID)); err != nil {
			return err
		}
	}
	if err := s.hgSimTouchOrder(ctx, tx, row, next, "system:refund", sale.ID, "after_sale.refunded"); err != nil {
		return err
	}
	if row.MembershipCard {
		return membersvc.HGRevokeOrderTx(ctx, tx, s.outbox, row.OrderID, sale.Amount)
	}
	if s.membershipGrowth {
		refunded := row.RefundedMinor + sale.Amount
		return memberrepo.HGRecordOrderRefundTx(ctx, tx, s.outbox, s.membershipGrowthRepo, s.membershipZone, hgevent.HGOrderGrowthChanged{
			UserID: row.owner, OrderID: row.OrderID, OrderVersion: row.Version + 1, OccurredAt: row.ServerNow,
			NetCent: uint64(row.AmountMinor - refunded), RefundID: refundID,
		})
	}
	return nil
}

type hgSimSalePage struct {
	Items      []hgSimAfterSaleView `json:"items"`      // 当前店铺最多 50 条售后。
	NextCursor string               `json:"nextCursor"` // 归属当前主体和店铺的继续读取游标。
}

func (s *HGSimTradeStore) hgSimShopSalePage(ctx context.Context, actor, shop, cursor string) (hgSimSalePage, error) {
	page := hgSimSalePage{Items: make([]hgSimAfterSaleView, 0, 50)}
	if err := hgSimRequireShop(ctx, s.db, actor, shop); err != nil {
		return page, err
	}
	scope, before := "after-sales:"+actor+":"+shop, "~"
	if cursor != "" {
		var err error
		before, err = s.hgSimCursorValue(scope, cursor)
		if err != nil || !hgID(before) {
			return page, hgerrors.New(hgerrors.HGCommonInvalidParam)
		}
	}
	rows, err := s.db.QueryContext(ctx, q.HGSimShopSalesSQL, shop, before)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		view, err := hgSimScanSale(rows)
		if err != nil {
			return page, err
		}
		if len(page.Items) == 50 {
			page.NextCursor = s.hgSimSignedCursor(scope, page.Items[49].ID)
			break
		}
		page.Items = append(page.Items, view)
	}
	return page, rows.Err()
}
