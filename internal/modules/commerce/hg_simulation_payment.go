package commerce

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"time"

	"MLC_GO/internal/modules/commerce/payment"
	membermodel "MLC_GO/internal/modules/membership/model"
	membersvc "MLC_GO/internal/modules/membership/service"
	"MLC_GO/internal/modules/trade"
	q "MLC_GO/internal/pkg/mysql/queries"
	"MLC_GO/internal/response/hgerrors"
)

type hgSimPaymentView struct {
	PaymentID       string             `json:"paymentId"`                 // 本人虚拟卡付款标识。
	OrderID         string             `json:"orderId"`                   // 本人关联订单。
	AmountMinor     int64              `json:"amountMinor,string"`        // 权威应付模拟人民币分。
	Currency        string             `json:"currency"`                  // CNY，模拟人民币。
	Status          trade.HGTradeState `json:"status"`                    // READY、PAID 或 CLOSED；以权威支付记录为准。
	ExpiresAt       time.Time          `json:"expiresAt"`                 // 权威数据库支付截止时间。
	ServerNow       time.Time          `json:"serverNow"`                 // UTC 服务器时钟。
	Version         uint64             `json:"version,string"`            // 同次读取的订单版本。
	Simulation      bool               `json:"simulation"`                // 固定为 true。
	Title           string             `json:"title"`                     // 订单创建时的商品名称。
	Quantity        uint32             `json:"quantity"`                  // 订单原始购买件数。
	Channel         string             `json:"channel,omitempty"`         // 已付款时的实际支付方式，待付款不预选渠道。
	RefundedMinor   int64              `json:"refundedMinor,string"`      // 已原路退回的累计金额，单位分。
	AfterSaleStatus string             `json:"afterSaleStatus,omitempty"` // 独立售后状态，无售后时省略。
}

type hgSimCashierView struct {
	hgSimPaymentView                     // 同次读取的支付事实。
	Card             *HGSimCardView      `json:"card"`      // 本人可用卡；未激活为 null。
	PINReady         bool                `json:"pinReady"`  // 本人是否设置模拟 PIN。
	AcceptNew        bool                `json:"acceptNew"` // 是否可以发起新的模拟付款。
	Channels         []payment.HGChannel `json:"channels"`  // 按服务端配置排序的本单支付方式。
}

type hgSimAttemptView struct {
	AttemptID string             `json:"attemptId"`     // 客户端原尝试业务 ID。
	PaymentID string             `json:"paymentId"`     // 权威支付业务 ID。
	OrderID   string             `json:"orderId"`       // 本人关联订单。
	Status    string             `json:"status"`        // SUCCEEDED、REJECTED；未提交的尝试返回 404。
	Code      hgerrors.Code      `json:"code"`          // 首次持久化的稳定结果码。
	Payment   trade.HGTradeState `json:"paymentStatus"` // 当前权威付款状态，独立于曾失败的历史尝试。
}

func hgSimPaymentState(status uint8) trade.HGTradeState {
	switch status {
	case 1:
		return trade.HGSimReady
	case 2:
		return trade.HGSimPaid
	case 4:
		return trade.HGSimClosed
	default:
		return ""
	}
}

func (s *HGSimTradeStore) hgSimPaymentView(ctx context.Context, buyer, id string) (hgSimPaymentView, error) {
	return hgPaymentSummary(ctx, s.db, buyer, id)
}

// hgPaymentSummary 按支付单和本人归属读取同一版本的交易与售后摘要。
func hgPaymentSummary(ctx context.Context, db hgTemplateQuerier, buyer, id string) (hgSimPaymentView, error) {
	view := hgSimPaymentView{PaymentID: id, Simulation: true}
	var status uint8
	err := db.QueryRowContext(ctx, q.HGPaymentSummarySQL, id, buyer, buyer).Scan(
		&view.OrderID, &view.Version, &view.AmountMinor, &view.Currency, &status, &view.ExpiresAt,
		&view.ServerNow, &view.Title, &view.Quantity, &view.RefundedMinor, &view.AfterSaleStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return hgSimPaymentView{}, hgerrors.New(hgerrors.HGPaymentOrderNotFound)
	}
	if err != nil {
		return hgSimPaymentView{}, err
	}
	view.Status = hgSimPaymentState(status)
	if view.Status == "" || view.Version == 0 || view.AmountMinor <= 0 || view.Currency != trade.HGSimCurrency ||
		view.RefundedMinor < 0 || view.RefundedMinor > view.AmountMinor {
		return hgSimPaymentView{}, hgerrors.New(hgerrors.HGCommonConflict)
	}
	if view.Status == trade.HGSimPaid {
		view.Channel = payment.HGMLCCard
	}
	return view, nil
}

func (s *HGSimTradeStore) hgSimCashier(ctx context.Context, buyer, id string) (hgSimCashierView, error) {
	view, err := s.hgSimPaymentView(ctx, buyer, id)
	if err != nil {
		return hgSimCashierView{}, err
	}
	result := hgSimCashierView{hgSimPaymentView: view, AcceptNew: s.acceptNew && s.pin != nil && s.channels.HGAllowsCard()}
	result.Channels = s.channels.HGOptions(result.AcceptNew, view.Status == trade.HGSimReady,
		view.AmountMinor, view.Currency, view.ServerNow, view.ExpiresAt)
	card, err := s.HGSimCard(ctx, buyer)
	if hgerrors.Resolve(err).Code == hgerrors.HGCommonNotFound {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	result.Card = &card
	state, err := s.hgSimPINState(ctx, buyer)
	result.PINReady = state.Enrolled
	return result, err
}

// hgPaymentAttemptResult 只供服务端核对重放，绑定摘要不进入查单响应。
type hgPaymentAttemptResult struct {
	challenge string        // 已消费的挑战 ID。
	card      string        // 原付款卡 ID。
	code      hgerrors.Code // 首次确认结果，200 为成功。
	binding   []byte        // 挑战的原会话摘要，新端包含渠道及尝试号。
}

func hgSimAttempt(ctx context.Context, db hgTemplateQuerier, buyer, payment, attempt string) (hgPaymentAttemptResult, error) {
	var result hgPaymentAttemptResult
	err := db.QueryRowContext(ctx, q.HGSimAttemptReadSQL, payment, attempt, buyer).Scan(
		&result.challenge, &result.card, &result.code, &result.binding)
	return result, err
}

func (s *HGSimTradeStore) hgSimAttemptView(ctx context.Context, buyer, payment, attempt string) (hgSimAttemptView, error) {
	target, err := hgSimReadPayment(ctx, s.db, buyer, payment)
	if err != nil {
		return hgSimAttemptView{}, err
	}
	result, err := hgSimAttempt(ctx, s.db, buyer, payment, attempt)
	if errors.Is(err, sql.ErrNoRows) {
		return hgSimAttemptView{}, hgerrors.New(hgerrors.HGCommonNotFound)
	}
	if err != nil {
		return hgSimAttemptView{}, err
	}
	status := "REJECTED"
	if result.code == 200 {
		status = "SUCCEEDED"
	}
	return hgSimAttemptView{attempt, payment, target.order, status, result.code, hgSimPaymentState(target.status)}, nil
}

// hgConfirmSimPayment 在执行 KDF 前读取已有尝试；同尝试不会重复验证或推进失败计数。
func (s *HGSimTradeStore) hgConfirmSimPayment(ctx context.Context, actor hgSimActor, input hgSimConfirmInput) (hgSimPaymentView, error) {
	if input.Channel != "" && input.Channel != payment.HGMLCCard {
		return hgSimPaymentView{}, hgerrors.New(hgerrors.HGPaymentChannelUnavailable)
	}
	if !hgID(input.PaymentID) || !hgID(input.CardID) || !hgID(input.AttemptID) || len(input.ChallengeID) != 64 || !hgID(input.ChallengeID) {
		return hgSimPaymentView{}, hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	target, err := hgSimReadPayment(ctx, s.db, actor.user, input.PaymentID)
	if err != nil {
		return hgSimPaymentView{}, err
	}
	if err = hgSimCheckAttempt(ctx, s.db, actor, input); !errors.Is(err, sql.ErrNoRows) {
		if err != nil {
			return hgSimPaymentView{}, err
		}
		s.hgTryVirtualMembershipFulfill(ctx, target.order)
		return s.hgSimPaymentView(ctx, actor.user, input.PaymentID)
	}
	if target.status == 2 {
		s.hgTryVirtualMembershipFulfill(ctx, target.order)
		return s.hgSimPaymentView(ctx, actor.user, input.PaymentID)
	}
	if !s.acceptNew || s.pin == nil || !s.channels.HGAllowsCard() {
		return hgSimPaymentView{}, hgerrors.New(hgerrors.HGPaymentChannelUnavailable)
	}
	if err = target.hgPayable(); err != nil {
		return hgSimPaymentView{}, err
	}
	proof, err := s.hgPrepareSimPIN(ctx, actor, input, target)
	if err != nil {
		// 同一挑战可能被另一标签页先提交；回查原尝试及权威付款，不重复执行。
		if replay := hgSimCheckAttempt(ctx, s.db, actor, input); !errors.Is(replay, sql.ErrNoRows) {
			if replay == nil {
				return s.hgSimPaymentView(ctx, actor.user, input.PaymentID)
			}
			return hgSimPaymentView{}, replay
		}
		return hgSimPaymentView{}, err
	}
	// 事务只接收一次性验证结果，把 PIN 与其他业务参数分离。
	input.PIN = ""
	if err = s.hgCommitSimPayment(ctx, actor, input, target.order, proof); err != nil {
		return hgSimPaymentView{}, err
	}
	s.hgTryVirtualMembershipFulfill(ctx, target.order)
	return s.hgSimPaymentView(ctx, actor.user, input.PaymentID)
}

// hgTryVirtualMembershipFulfill 在支付提交后尽力即时开通；即使请求取消或失败也不回滚付款。
func (s *HGSimTradeStore) hgTryVirtualMembershipFulfill(ctx context.Context, orderID string) {
	if s.membershipSub == nil {
		return
	}
	var virtual bool
	if err := s.db.QueryRowContext(ctx, q.HGMembershipIsVirtualOrderSQL, orderID).Scan(&virtual); err == nil && virtual {
		s.membershipSub.HGFulfillNow(ctx, orderID)
	}
}

// HGConfigureMembershipSubscription 在 debug 开启会员时注入虚拟履约服务。
func (s *HGSimTradeStore) HGConfigureMembershipSubscription(svc *membersvc.HGSubscriptionService) {
	s.membershipSub = svc
}

func hgSimCheckAttempt(ctx context.Context, db hgTemplateQuerier, actor hgSimActor, input hgSimConfirmInput) error {
	result, err := hgSimAttempt(ctx, db, actor.user, input.PaymentID, input.AttemptID)
	if err != nil {
		return err
	}
	if result.challenge != input.ChallengeID || result.card != input.CardID || actor.session == "" ||
		subtle.ConstantTimeCompare(result.binding, hgPaymentBinding(actor.session, input.Channel, input.AttemptID)) != 1 {
		return hgerrors.New(hgerrors.HGPaymentIdempotencyConflict)
	}
	if result.code != 200 {
		return hgerrors.New(result.code)
	}
	return nil
}

func (s *HGSimTradeStore) hgCommitSimPayment(ctx context.Context, actor hgSimActor, input hgSimConfirmInput, order string, proof hgSimPINProof) error {
	var code hgerrors.Code
	err := s.hgTransact(ctx, func(tx *sql.Tx) error {
		var applyErr error
		code, applyErr = s.hgApplyCardPayment(ctx, tx, actor, input, order, proof)
		return applyErr
	})
	if err == nil && code != 200 {
		err = hgerrors.New(code)
	}
	return err
}

// hgApplyCardPayment 在调用方短事务内消费授权并应用付款。业务拒绝需提交尝试记录，技术错误必须回滚。
func (s *HGSimTradeStore) hgApplyCardPayment(ctx context.Context, tx *sql.Tx, actor hgSimActor, input hgSimConfirmInput, order string, proof hgSimPINProof) (hgerrors.Code, error) {
	row, err := hgSimLockOrder(ctx, tx, actor.user, order)
	if err != nil {
		return 0, err
	}
	if row.PaymentID != input.PaymentID {
		return 0, hgerrors.New(hgerrors.HGPaymentOrderNotFound)
	}
	if err = hgSimCheckAttempt(ctx, tx, actor, input); !errors.Is(err, sql.ErrNoRows) {
		return 200, err
	}
	if row.paymentStatus == 2 {
		return 200, nil
	}
	target := hgSimPaymentTarget{row.OrderID, row.Version, row.AmountMinor, row.Currency, row.paymentStatus, row.PayDeadline, row.ServerNow}
	if err = target.hgPayable(); err != nil {
		return 0, err
	}
	if !trade.HGSimCanTransition(trade.HGSimOrders, row.Status, trade.HGSimPaid) {
		return 0, hgerrors.New(hgerrors.HGMallOrderStatusConflict)
	}
	code, err := hgSimConsumePIN(ctx, tx, actor, input, target, proof)
	if err != nil {
		return 0, err
	}
	if code == 200 {
		if row.MembershipCard {
			if !s.membershipGrowth {
				return 0, hgerrors.New(hgerrors.HGPaymentChannelUnavailable)
			}
			if err := membersvc.HGCheckOrderPayableTx(ctx, tx, row.OrderID, row.owner, row.AmountMinor); err != nil {
				if errors.Is(err, membermodel.HGErrQuoteConflict) {
					return 0, hgerrors.Wrap(hgerrors.HGCommonConflict, err)
				}
				return 0, err
			}
		}
		code, err = hgSimPayFromCard(ctx, tx, row, input.CardID)
		if err != nil {
			return 0, err
		}
	}
	if _, err = tx.ExecContext(ctx, q.HGSimAttemptInsertSQL, row.PaymentID, input.AttemptID, input.ChallengeID, actor.user, input.CardID, code); err != nil {
		return 0, err
	}
	if code != 200 {
		return code, nil
	}
	if row.MembershipCard {
		// 会员卡只进入虚拟履约队列，原支付事实与履约凭证共用一次提交。
		if err = membersvc.HGMarkOrderPaidTx(ctx, tx, row.OrderID, row.owner, row.AmountMinor); err != nil {
			return 0, err
		}
	}
	return code, s.hgRecordChange(ctx, tx, hgSimChange{order: row.OrderID, version: row.Version + 1, action: "payment.paid",
		actor: actor.user, request: input.AttemptID, from: row.Status, to: trade.HGSimPaid})
}

func hgSimPayFromCard(ctx context.Context, tx *sql.Tx, row hgSimOrderRow, cardID string) (hgerrors.Code, error) {
	card, account, err := hgSimReadCard(ctx, tx, row.owner)
	if err != nil {
		return 0, err
	}
	if card.ID != cardID {
		return 0, hgerrors.New(hgerrors.HGPaymentChallengeInvalid)
	}
	// 预占属于本订单；库存锁在账户锁之前获取，失败付款不写库存。
	var held int64
	err = tx.QueryRowContext(ctx, q.HGSimHeldAndInventoryLockSQL, row.OrderID, row.ProductID, row.skuCode, row.Quantity).Scan(&held)
	if errors.Is(err, sql.ErrNoRows) || err == nil && held < int64(row.Quantity) {
		return 0, hgerrors.New(hgerrors.HGMallStockReservationExpired)
	}
	if err != nil {
		return 0, err
	}
	escrow, err := hgSimEnsureAccount(ctx, tx, hgSimAccountEscrow, row.OrderID)
	if err != nil {
		return 0, err
	}
	if _, err = hgSimPostTransfer(ctx, tx, hgSimTransfer{"PAYMENT", row.PaymentID, account, escrow, row.AmountMinor}); err != nil {
		switch code := hgerrors.Resolve(err).Code; code {
		case hgerrors.HGPaymentBalanceInsufficient, hgerrors.HGPaymentCardFrozen:
			return code, nil
		default:
			return 0, err
		}
	}
	for _, update := range []struct {
		query string
		args  []any
	}{
		{q.HGSimPaymentCommitSQL, []any{row.PaymentID}},
		{q.HGCommerceCheckoutReservationSellSQL, []any{row.OrderID}},
		{q.HGCommerceCheckoutStockSellSQL, []any{row.Quantity, row.Quantity, row.ProductID, row.skuCode, row.Quantity}},
		{q.HGCommerceCheckoutTradePaidSQL, []any{row.ServerNow, row.OrderID}},
		{q.HGSimCommercePaidSQL, []any{row.OrderID}},
		{q.HGSimOrderStateSQL, []any{trade.HGSimPaid, "", row.OrderID, row.Version, row.Status}},
	} {
		if err = hgExactlyOne(tx.ExecContext(ctx, update.query, update.args...)); err != nil {
			return 0, err
		}
	}
	if !row.MembershipCard {
		if err = hgExactlyOne(tx.ExecContext(ctx, q.HGSimFulfillmentInsertSQL, row.OrderID, row.ShopID)); err != nil {
			return 0, err
		}
	}
	return 200, nil
}

// HGStartSimExpiryWorker 仅处理独立虚拟卡环境的到期未支付单，维护模式仍执行。
func HGStartSimExpiryWorker(store *HGSimTradeStore) *HGExpiryWorker {
	if store == nil {
		return nil
	}
	return hgStartCommerceBatch(store.hgExpireSimOrders, 5*time.Second, "虚拟卡商城过期关单")
}

func (s *HGSimTradeStore) hgExpireSimOrders(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, q.HGSimDueCheckoutSQL)
	if err != nil {
		return err
	}
	ids := make([]string, 0, 20)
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
		if err = s.hgCloseSimOrder(ctx, "", id, true); err != nil && hgerrors.Resolve(err).Code != hgerrors.HGMallOrderStatusConflict {
			result = errors.Join(result, err)
		}
	}
	return result
}
