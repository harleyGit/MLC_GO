package commerce

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"

	"MLC_GO/internal/modules/trade"
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"MLC_GO/internal/response/hgerrors"
)

const hgSimSaleManual trade.HGTradeState = "MANUAL_REVIEW"

type hgSimAfterSaleView struct {
	ID             string             `json:"afterSaleId"`          // 售后单 ID，永久指向该次申请。
	OrderID        string             `json:"orderId"`              // 权威成交订单。
	ShopID         string             `json:"shopId"`               // 已验证成交店铺。
	Quantity       uint32             `json:"quantity"`             // 单 SKU 退款/退回件数。
	Amount         int64              `json:"amountMinor,string"`   // 服务端计算的模拟人民币分。
	Reason         string             `json:"reason"`               // 买家输入的申请说明；不向无关用户返回。
	RequiresReturn bool               `json:"requiresReturn"`       // 揽收后需要授权店主验收退货。
	Status         trade.HGTradeState `json:"status"`               // 售后状态，REFUNDED 才表示退款已经入账。
	Version        uint64             `json:"version,string"`       // 店主审核依赖的权威售后版本。
	ProofRef       string             `json:"proofRef,omitempty"`   // 店主已核验的内部退货工单号。
	ReviewNote     string             `json:"reviewNote,omitempty"` // 复核拒绝原因。
	Exception      string             `json:"exception,omitempty"`  // 需要人工处理的原因码；此状态没有原路成功。
	RefundID       string             `json:"refundId,omitempty"`   // 已与原支付核对且提交入账的退款单 ID。
	CreatedAt      time.Time          `json:"createdAt"`            // 申请 UTC 时间。
	UpdatedAt      time.Time          `json:"updatedAt"`            // 最近处理 UTC 时间。
}

type hgSimSaleInput struct {
	OrderID   string `json:"orderId"`   // 当前买家的有余额可退订单。
	RequestID string `json:"requestId"` // 同一申请的稳定请求 ID。
	Quantity  uint32 `json:"quantity"`  // 退款件数，不接受客户计算的金额。
	Reason    string `json:"reason"`    // 1–240 字符纯文本说明。
}

type hgSimSaleReviewInput struct {
	ShopID    string `json:"shopId"`             // 当前已批准且获售后权限的店铺。
	SaleID    string `json:"afterSaleId"`        // 待审核的本店售后。
	RequestID string `json:"requestId"`          // 当前审核命令的稳定请求 ID。
	Version   uint64 `json:"version,string"`     // 审核基于的售后版本。
	Decision  string `json:"decision"`           // approve、receiveReturn 或 reject。
	ProofRef  string `json:"proofRef,omitempty"` // 确认退货时必传已核验工单编号。
	Reason    string `json:"reason,omitempty"`   // 拒绝时必传纯文本说明。
}

func hgSimScanSale(row interface{ Scan(...any) error }) (hgSimAfterSaleView, error) {
	var view hgSimAfterSaleView
	err := row.Scan(&view.ID, &view.OrderID, &view.ShopID, &view.Quantity, &view.Amount, &view.Reason, &view.RequiresReturn,
		&view.Status, &view.Version, &view.ProofRef, &view.ReviewNote, &view.Exception, &view.RefundID, &view.CreatedAt, &view.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = hgerrors.New(hgerrors.HGCommonNotFound)
	}
	return view, err
}

func hgSimRefundAmount(row hgSimOrderRow, quantity uint32) (int64, error) {
	if quantity == 0 || quantity > row.RemainingQuantity || row.Quantity == 0 || row.AmountMinor <= 0 ||
		row.AmountMinor%int64(row.Quantity) != 0 || row.AmountMinor/int64(row.Quantity)*int64(row.refundedQuantity) != row.RefundedMinor {
		return 0, hgerrors.New(hgerrors.HGPaymentRefundNotAllowed)
	}
	return row.AmountMinor / int64(row.Quantity) * int64(quantity), nil
}

// hgSimRequestAfterSale 以原订单及件数生成退款金额；原请求重放不会重新冻结、取消预约或生成售后单。
func (s *HGSimTradeStore) hgSimRequestAfterSale(ctx context.Context, buyer string, input hgSimSaleInput) (hgSimAfterSaleView, error) {
	if buyer == "" || !hgID(input.OrderID) || !hgID(input.RequestID) || !hgText(input.Reason, 240, true) {
		return hgSimAfterSaleView{}, hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	cmd := hgSimCommand{actor: buyer, operation: "request_after_sale", key: input.RequestID,
		hash: hgSimHash(input.OrderID, strconv.FormatUint(uint64(input.Quantity), 10), input.Reason)}
	id := util.GenerateBusinessID("SIMSALE")
	err := s.hgTransact(ctx, func(tx *sql.Tx) error {
		row, err := hgSimLockOrder(ctx, tx, buyer, input.OrderID)
		if err != nil {
			return err
		}
		if saved, found, err := hgSimReplayCommand(ctx, tx, cmd); err != nil || found {
			id = saved
			return err
		}
		if row.PaymentStatus != trade.HGSimPaid || row.Status == trade.HGSimRefunded {
			return hgerrors.New(hgerrors.HGPaymentRefundNotAllowed)
		}
		amount, err := hgSimRefundAmount(row, input.Quantity)
		if err != nil {
			return err
		}
		var f hgSimFulfillment
		if row.MembershipCard {
			if row.Status != trade.HGSimPaid || row.AfterSaleID != "" && row.AfterSaleStatus != trade.HGSimRejected {
				return hgerrors.New(hgerrors.HGMallAfterSaleBlocked)
			}
		} else {
			f, err = hgSimLoadFulfillment(ctx, tx, row)
			if err != nil {
				return err
			}
		}
		if f.blocked {
			return hgerrors.New(hgerrors.HGMallAfterSaleBlocked)
		}
		requiresReturn := row.Status != trade.HGSimPaid
		if !requiresReturn && f.shipment != "" {
			if err = hgExactlyOne(tx.ExecContext(ctx, q.HGSimShipmentCancelSQL, f.shipment, row.OrderID)); err != nil {
				return err
			}
			if err = hgExactlyOne(tx.ExecContext(ctx, q.HGSimFulfillmentUpdateSQL, trade.HGSimPacked, "", nil, row.OrderID, f.state, f.shipment)); err != nil {
				return err
			}
		}
		status, exception := trade.HGSimRequested, ""
		if row.SettlementStatus == trade.HGSimSettled {
			status, exception = hgSimSaleManual, "SETTLEMENT_FUNDED"
		}
		if _, err = tx.ExecContext(ctx, q.HGSimSaleCreateSQL, id, row.OrderID, buyer, row.ShopID, input.Quantity,
			amount, input.Reason, requiresReturn, status, exception); err != nil {
			return err
		}
		if !row.MembershipCard {
			if err = hgExactlyOne(tx.ExecContext(ctx, q.HGSimSaleHoldSQL, row.OrderID)); err != nil {
				return err
			}
		}
		if err = s.hgSimSaleOrderChange(ctx, tx, row, id, status, buyer, input.RequestID, "after_sale.requested"); err != nil {
			return err
		}
		return hgSimSaveCommand(ctx, tx, cmd, id)
	})
	if err != nil {
		return hgSimAfterSaleView{}, err
	}
	return hgSimScanSale(s.db.QueryRowContext(ctx, q.HGSimBuyerSaleSQL, id, buyer))
}

func (s *HGSimTradeStore) hgSimSaleOrderChange(ctx context.Context, tx *sql.Tx, row hgSimOrderRow, id string,
	status trade.HGTradeState, actor, request, action string) error {
	if err := hgExactlyOne(tx.ExecContext(ctx, q.HGSimSaleOrderLinkSQL, id, status, row.OrderID, row.Version)); err != nil {
		return err
	}
	return s.hgSimTouchOrder(ctx, tx, row, row.Status, actor, request, action)
}

func hgSimReviewDecision(input hgSimSaleReviewInput, sale hgSimAfterSaleView) (trade.HGTradeState, error) {
	switch input.Decision {
	case "approve":
		if sale.Status == trade.HGSimRequested {
			if sale.RequiresReturn {
				return trade.HGSimWaitReturn, nil
			}
			return trade.HGSimRefundPending, nil
		}
	case "receiveReturn":
		if sale.Status == trade.HGSimWaitReturn && hgID(input.ProofRef) {
			return trade.HGSimRefundPending, nil
		}
	case "reject":
		if (sale.Status == trade.HGSimRequested || sale.Status == trade.HGSimWaitReturn || sale.Status == hgSimSaleManual) &&
			hgText(input.Reason, 240, true) {
			return trade.HGSimRejected, nil
		}
	default:
		return "", hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	return "", hgerrors.New(hgerrors.HGMallOrderStatusConflict)
}

// hgSimReviewAfterSale 核验店铺、订单与售后版本；退货验收须由具备本店审核权限的主体登记凭证。
func (s *HGSimTradeStore) hgSimReviewAfterSale(ctx context.Context, actor string, input hgSimSaleReviewInput) (hgSimAfterSaleView, error) {
	if !hgID(input.SaleID) || !hgID(input.RequestID) || input.Version == 0 ||
		!hgText(input.Reason, 240, false) || input.ProofRef != "" && !hgID(input.ProofRef) {
		return hgSimAfterSaleView{}, hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	if err := hgSimRequireShop(ctx, s.db, actor, input.ShopID); err != nil {
		return hgSimAfterSaleView{}, err
	}
	initial, err := hgSimScanSale(s.db.QueryRowContext(ctx, q.HGSimShopSaleSQL, input.SaleID, input.ShopID))
	if err != nil {
		return hgSimAfterSaleView{}, err
	}
	cmd := hgSimCommand{actor: actor, operation: "review_after_sale", key: input.RequestID,
		hash: hgSimHash(input.ShopID, input.SaleID, strconv.FormatUint(input.Version, 10), input.Decision, input.ProofRef, input.Reason)}
	err = s.hgTransact(ctx, func(tx *sql.Tx) error {
		if err := hgSimRequireShop(ctx, tx, actor, input.ShopID); err != nil {
			return err
		}
		row, err := hgSimLockMerchantOrder(ctx, tx, input.ShopID, initial.OrderID)
		if err != nil {
			return err
		}
		if _, found, err := hgSimReplayCommand(ctx, tx, cmd); err != nil || found {
			return err
		}
		if row.AfterSaleID != input.SaleID || !row.refundBlocked && !row.MembershipCard {
			return hgerrors.New(hgerrors.HGMallOrderStatusConflict)
		}
		sale, err := hgSimScanSale(tx.QueryRowContext(ctx, q.HGSimShopSaleSQL, input.SaleID, input.ShopID))
		if err != nil {
			return err
		}
		if sale.Version != input.Version {
			return hgerrors.New(hgerrors.HGMallOrderStatusConflict)
		}
		next, err := hgSimReviewDecision(input, sale)
		if err != nil {
			return err
		}
		nextAttempt := sql.NullTime{Time: row.ServerNow, Valid: next == trade.HGSimRefundPending}
		var proof string
		if input.Decision == "receiveReturn" {
			proof = input.ProofRef
		}
		if err = hgExactlyOne(tx.ExecContext(ctx, q.HGSimSaleReviewSQL, next, proof, input.Reason, nextAttempt, sale.ID, sale.Version, sale.Status)); err != nil {
			return err
		}
		if next == trade.HGSimRejected {
			if err = s.hgSimReleaseSaleHold(ctx, tx, row); err != nil {
				return err
			}
		}
		if err = s.hgSimSaleOrderChange(ctx, tx, row, sale.ID, next, actor, input.RequestID, "after_sale.reviewed"); err != nil {
			return err
		}
		return hgSimSaveCommand(ctx, tx, cmd, sale.ID)
	})
	if err != nil {
		return hgSimAfterSaleView{}, err
	}
	return hgSimScanSale(s.db.QueryRowContext(ctx, q.HGSimShopSaleSQL, input.SaleID, input.ShopID))
}

func (s *HGSimTradeStore) hgSimReleaseSaleHold(ctx context.Context, tx *sql.Tx, row hgSimOrderRow) error {
	if row.MembershipCard {
		return nil // 会员卡由订单锁和售后状态保护，无物流冻结行。
	}
	return hgExactlyOne(tx.ExecContext(ctx, q.HGSimSaleReleaseSQL, row.ServerNow.Add(s.receiptAfter), row.OrderID))
}
