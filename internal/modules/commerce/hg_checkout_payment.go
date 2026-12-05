package commerce

import (
	config "MLC_GO/internal/pkg/config"
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"MLC_GO/internal/response/hgerrors"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"
	"time"
)

const (
	hgCheckoutPending   = 1 // 尚未确认收款。
	hgCheckoutPaid      = 2 // 已收款且可以履约。
	hgCheckoutClosed    = 5 // 未收款并已安全关闭。
	hgCheckoutRefunded  = 6 // 原渠道退款与币退还均确认。
	hgCheckoutGroupPaid = 7 // 已收款，库存保持预占等待成团。
	hgCheckoutRefunding = 8 // 停止履约，需渠道退款确认。
)

// HGFormalOrderStatus 是买家自己的正式订单状态，不暴露渠道流水、地址或其他团员。
type HGFormalOrderStatus struct {
	OrderID    string         `json:"orderId"`         // 正式 CNY 订单 ID。
	Status     uint8          `json:"status"`          // 1待付、2待发货、3已发货、4完成、5已关闭、6已退款、7待成团、8退款中。
	AmountCent int64          `json:"amountCent"`      // 固定应付现金，人民币分。
	CoinCount  uint64         `json:"redeemCoins"`     // 该单原始抵扣整枚 M 币数。
	Closing    bool           `json:"closing"`         // 待付订单已请求关闭，未确认前不能再发起支付。
	ExpireAt   time.Time      `json:"expireAt"`        // 付款窗口截止时间，UTC。
	Group      *HGFormalGroup `json:"group,omitempty"` // 只有拼单显示团进度。
}

type hgFormalRow struct {
	HGFormalOrderStatus
	owner      string         // 下单买家，经 JWT 校验或仅由过期任务使用。
	product    string         // 库存所属商品。
	skuCode    string         // 库存稳定编码。
	quantity   uint32         // 同单件数，拼单固定为一。
	charge     HGFormalCharge // 支付单固定金额与渠道配置快照。
	groupID    string         // 非空必须先锁团再锁订单。
	debitID    uint64         // 钱包原扣减流水；0 为未抵扣。
	started    bool           // 已在锁下声明发起渠道，取消时不得假设未支付。
	refundID   string         // 一单一次的原路退款单；空表示尚未申请。
	payment    uint8          // payment_order 状态：待确认、已确认或已关闭。
	externalID string         // 服务器已验证的外部收款单号。
}

func (s *HGFormalCheckout) hgEnabled() bool {
	return s != nil && s.cfg.Gateway != nil && config.IsCommerceFormalEnvironment()
}

func hgReadFormalRow(ctx context.Context, db hgTemplateQuerier, id, user string, lock bool) (hgFormalRow, error) {
	query := q.HGCommerceCheckoutGetSQL
	if lock {
		query = q.HGCommerceCheckoutLockSQL
	}
	var row hgFormalRow
	p := &row.charge
	err := db.QueryRowContext(ctx, query, id).Scan(&row.OrderID, &row.owner, &row.product, &row.skuCode, &row.quantity, &row.Status, &row.ExpireAt, &row.AmountCent,
		&p.PaymentID, &row.groupID, &row.CoinCount, &row.debitID, &row.started, &row.Closing, &row.refundID, &row.payment, &p.Channel, &p.MerchantID, &row.externalID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && user != "" && row.owner != user) {
		return hgFormalRow{}, ErrHGForbidden
	}
	p.OrderID, p.Currency, p.AmountCent, p.ExpireAt = row.OrderID, "CNY", row.AmountCent, row.ExpireAt
	return row, err
}

func (s *HGFormalCheckout) hgLockOrder(ctx context.Context, tx *sql.Tx, id, user string) (hgFormalRow, error) {
	row, err := hgReadFormalRow(ctx, tx, id, user, false)
	if err != nil {
		return row, err
	}
	var group *HGFormalGroup
	if row.groupID != "" {
		g, err := hgScanFormalGroup(tx.QueryRowContext(ctx, q.HGCommerceGroupLockSQL, row.groupID))
		if err != nil {
			return row, err
		}
		group = &g
	}
	row, err = hgReadFormalRow(ctx, tx, id, user, true)
	row.Group = group
	return row, err
}

// HGStatus 返回本人订单。它是只读查询，不启动扣款或退款。
func (s *HGFormalCheckout) HGStatus(ctx context.Context, user, id string) (HGFormalOrderStatus, error) {
	if !s.hgEnabled() {
		return HGFormalOrderStatus{}, ErrHGPaymentUnavailable
	}
	if user == "" || !hgID(id) {
		return HGFormalOrderStatus{}, ErrHGInvalid
	}
	row, err := hgReadFormalRow(ctx, s.store.db, id, user, false)
	if err == nil && row.groupID != "" {
		group, readErr := hgScanFormalGroup(s.store.db.QueryRowContext(ctx, q.HGCommerceGroupGetSQL, row.groupID))
		if readErr != nil {
			return HGFormalOrderStatus{}, readErr
		}
		row.Group = &group
	}
	return row.HGFormalOrderStatus, err
}

func (s *HGFormalCheckout) hgChannelMatches(charge HGFormalCharge) bool {
	return charge.Channel == s.cfg.Channel && charge.MerchantID == s.cfg.MerchantID
}

// HGStart 先在订单锁下登记渠道发起，再调用外部接口；响应未知时沿用原支付 ID。
func (s *HGFormalCheckout) HGStart(ctx context.Context, user, id string) (string, error) {
	if !s.hgEnabled() {
		return "", ErrHGPaymentUnavailable
	}
	if user == "" || !hgID(id) {
		return "", ErrHGInvalid
	}
	tx, err := s.store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	row, err := s.hgLockOrder(ctx, tx, id, user)
	if err != nil {
		return "", err
	}
	if !s.hgChannelMatches(row.charge) {
		return "", ErrHGPaymentUnavailable
	}
	if row.Status != hgCheckoutPending || row.Closing || row.payment != 1 || !row.ExpireAt.After(time.Now().UTC()) ||
		(row.Group != nil && (row.Group.Status != 1 || !row.Group.ExpireAt.After(time.Now().UTC()))) {
		return "", hgerrors.New(hgerrors.HGMallOrderStatusConflict)
	}
	if !row.started {
		if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCheckoutStartSQL, id)); err != nil {
			return "", err
		}
	}
	if err = tx.Commit(); err != nil {
		return "", err
	}
	raw, err := s.cfg.Gateway.HGStart(ctx, row.charge)
	if err != nil || len(raw) > 4096 {
		return "", ErrHGPaymentUnavailable
	}
	link, parseErr := url.Parse(raw)
	if parseErr != nil || link.Scheme != "https" || link.User != nil || link.Host != s.cfg.RedirectHost || link.Opaque != "" {
		return "", ErrHGPaymentUnavailable
	}
	return link.String(), nil
}

// HGRefresh 由买家主动查询渠道事实；界面永远不能上传支付结果。
func (s *HGFormalCheckout) HGRefresh(ctx context.Context, user, id string) (HGFormalOrderStatus, error) {
	if !s.hgEnabled() {
		return HGFormalOrderStatus{}, ErrHGPaymentUnavailable
	}
	if user == "" || !hgID(id) {
		return HGFormalOrderStatus{}, ErrHGInvalid
	}
	if err := s.hgReconcile(ctx, user, id); err != nil {
		return HGFormalOrderStatus{}, err
	}
	return s.HGStatus(ctx, user, id)
}

func hgValidFormalReference(ref string) bool {
	if len(ref) == 0 || len(ref) > 128 {
		return false
	}
	for _, c := range ref {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("_-.", c) {
			continue
		}
		return false
	}
	return true
}

func hgFormalProofMatches(p HGFormalCharge, proof HGFormalProof) bool {
	return p.PaymentID == proof.PaymentID && p.MerchantID == proof.MerchantID && p.Channel == proof.Channel &&
		p.Currency == proof.Currency && p.AmountCent == proof.AmountCent
}

func (s *HGFormalCheckout) hgReconcile(ctx context.Context, user, id string) error {
	row, err := hgReadFormalRow(ctx, s.store.db, id, user, false)
	if err != nil {
		return err
	}
	if !s.hgChannelMatches(row.charge) {
		return ErrHGPaymentUnavailable
	}
	switch row.Status {
	case hgCheckoutPending:
		shouldClose := row.Closing || !row.ExpireAt.After(time.Now().UTC())
		if !row.started {
			if !shouldClose {
				return nil
			}
			return s.hgApplyCharge(ctx, user, id, HGFormalProof{}, true)
		}
		proof, err := s.cfg.Gateway.HGCheck(ctx, row.charge, shouldClose)
		if err != nil {
			return ErrHGPaymentUnavailable
		}
		if proof.Status == "PENDING" {
			return nil
		}
		return s.hgApplyCharge(ctx, user, id, proof, false)
	case hgCheckoutGroupPaid:
		if err := s.hgRequestRefund(ctx, user, id, true); err != nil {
			return err
		}
		// 超时失败的订单已置为退款中，独立队列下一轮对账。
	case hgCheckoutRefunding:
		return s.hgReconcileRefund(ctx, row)
	}
	return nil
}

func (s *HGFormalCheckout) hgApplyCharge(ctx context.Context, user, id string, proof HGFormalProof, neverStarted bool) error {
	tx, err := s.store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	row, err := s.hgLockOrder(ctx, tx, id, user)
	if err != nil {
		return err
	}
	if row.Status != hgCheckoutPending {
		// 并发对账不能把确认过的支付标识改成另一笔。
		if proof.Status == "PAID" && (row.payment != 2 || row.externalID != proof.ExternalID || !hgFormalProofMatches(row.charge, proof)) {
			return ErrHGConflict
		}
		return nil
	}
	now := time.Now().UTC()
	if neverStarted {
		if row.started || (!row.Closing && row.ExpireAt.After(now)) {
			return nil
		}
		proof.Status = "CLOSED" // 同一行锁内证明没有任何渠道请求。
	} else if !row.started || !hgFormalProofMatches(row.charge, proof) {
		return hgerrors.New(hgerrors.HGPaymentCallbackInvalid)
	}
	switch proof.Status {
	case "CLOSED":
		if err = s.hgCloseFormalTx(ctx, tx, row); err != nil {
			return err
		}
	case "PAID":
		if !hgValidFormalReference(proof.ExternalID) || proof.PaidAt.IsZero() || proof.PaidAt.After(now.Add(30*time.Second)) {
			return hgerrors.New(hgerrors.HGPaymentCallbackInvalid)
		}
		if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCheckoutPaidSQL, proof.ExternalID, proof.PaidAt.UTC(), row.charge.PaymentID)); err != nil {
			return hgDBError(err)
		}
		groupExpired := row.Group != nil && (row.Group.Status != 1 || !row.Group.ExpireAt.After(now))
		if groupExpired && row.Group.Status == 1 {
			if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceGroupFailSQL, row.groupID)); err != nil {
				return err
			}
			row.Group.Status = 3
		}
		if row.Closing || !proof.PaidAt.Before(row.ExpireAt) || groupExpired {
			if err = s.hgScheduleRefund(ctx, tx, row, "超时或关闭后收到实际款项", 1); err != nil {
				return err
			}
		} else if err = s.hgAcceptFormalPaid(ctx, tx, row, proof.PaidAt.UTC()); err != nil {
			return err
		}
	default:
		return hgerrors.New(hgerrors.HGPaymentCallbackInvalid)
	}
	return tx.Commit()
}

func (s *HGFormalCheckout) hgAcceptFormalPaid(ctx context.Context, tx *sql.Tx, row hgFormalRow, paidAt time.Time) error {
	if err := hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCheckoutTradePaidSQL, paidAt, row.OrderID)); err != nil {
		return err
	}
	if row.Group == nil {
		if err := hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCheckoutReservationSellSQL, row.OrderID)); err != nil {
			return err
		}
		if err := hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCheckoutStockSellSQL, row.quantity, row.quantity, row.product, row.skuCode, row.quantity)); err != nil {
			return err
		}
		if err := hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCheckoutStateSQL, hgCheckoutPaid, row.OrderID, hgCheckoutPending)); err != nil {
			return err
		}
		return hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCheckoutCheckSQL, nil, row.OrderID))
	}
	if err := hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCheckoutStateSQL, hgCheckoutGroupPaid, row.OrderID, hgCheckoutPending)); err != nil {
		return err
	}
	groupStatus := 1
	if row.Group.Paid+1 == row.Group.Target {
		groupStatus = 2
	}
	if err := hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceGroupPaidSQL, groupStatus, row.groupID)); err != nil {
		return err
	}
	if groupStatus == 1 {
		_, err := tx.ExecContext(ctx, q.HGCommerceCheckoutCheckSQL, row.Group.ExpireAt, row.OrderID)
		return err
	}
	sold, err := tx.ExecContext(ctx, q.HGCommerceGroupSellSQL, row.groupID)
	if err = hgCheckoutAffected(sold, err, row.Group.Target); err != nil {
		return err
	}
	ready, err := tx.ExecContext(ctx, q.HGCommerceGroupFulfillSQL, row.groupID)
	if err = hgCheckoutAffected(ready, err, row.Group.Target); err != nil {
		return err
	}
	total := row.Group.Target
	if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCheckoutStockSellSQL, total, total, row.product, row.skuCode, total)); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, q.HGCommerceGroupDoneChecksSQL, row.groupID)
	return err
}

func hgCheckoutAffected(result sql.Result, err error, want uint8) error {
	if err != nil {
		return err
	}
	got, err := result.RowsAffected()
	if err == nil && got != int64(want) {
		return ErrHGConflict
	}
	return err
}

func (s *HGFormalCheckout) hgReturnCoins(ctx context.Context, tx *sql.Tx, row hgFormalRow) error {
	if row.CoinCount == 0 {
		return nil
	}
	_, err := s.coins.HGMarketTx(ctx, tx, "refund", row.owner, row.OrderID, row.CoinCount, row.debitID)
	return err
}

func hgReleaseFormal(ctx context.Context, tx *sql.Tx, row hgFormalRow) error {
	if row.Status == hgCheckoutPaid {
		if err := hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCheckoutRestockReservationSQL, row.OrderID)); err != nil {
			return err
		}
		return hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCheckoutRestockSQL, row.quantity, row.quantity, row.product, row.skuCode, row.quantity))
	}
	if err := hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceReservationReleaseSQL, row.OrderID)); err != nil {
		return err
	}
	if err := hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceStockReleaseSQL, row.quantity, row.quantity, row.product, row.skuCode, row.quantity)); err != nil {
		return err
	}
	if row.Status == hgCheckoutPending && row.Group != nil && row.Group.Status == 1 {
		return hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceGroupUnholdSQL, row.groupID))
	}
	return nil
}

func (s *HGFormalCheckout) hgCloseFormalTx(ctx context.Context, tx *sql.Tx, row hgFormalRow) error {
	if err := hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCheckoutClosedSQL, row.charge.PaymentID)); err != nil {
		return err
	}
	if err := hgReleaseFormal(ctx, tx, row); err != nil {
		return err
	}
	if err := s.hgReturnCoins(ctx, tx, row); err != nil {
		return err
	}
	if err := hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCheckoutStateSQL, hgCheckoutClosed, row.OrderID, hgCheckoutPending)); err != nil {
		return err
	}
	if err := hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceTradeCloseSQL, row.OrderID)); err != nil {
		return err
	}
	return hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCheckoutCheckSQL, nil, row.OrderID))
}

func (s *HGFormalCheckout) hgScheduleRefund(ctx context.Context, tx *sql.Tx, row hgFormalRow, reason string, fromTrade uint8) error {
	if err := hgReleaseFormal(ctx, tx, row); err != nil {
		return err
	}
	id := util.GenerateBusinessID("COMREF")
	hash := sha256.Sum256([]byte(id))
	if _, err := tx.ExecContext(ctx, q.HGCommerceCheckoutRefundSQL, id, row.OrderID, row.charge.PaymentID, row.owner,
		"live-refund:"+row.OrderID, hex.EncodeToString(hash[:]), row.AmountCent, reason); err != nil {
		return err
	}
	if err := hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCheckoutMarkRefundSQL, id, row.OrderID)); err != nil {
		return err
	}
	if err := hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCheckoutStateSQL, hgCheckoutRefunding, row.OrderID, row.Status)); err != nil {
		return err
	}
	return hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCheckoutTradeRefundSQL, 6, row.OrderID, fromTrade))
}

func (s *HGFormalCheckout) hgRequestRefund(ctx context.Context, user, id string, expiredGroup bool) error {
	tx, err := s.store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	row, err := s.hgLockOrder(ctx, tx, id, user)
	if err != nil {
		return err
	}
	reason := "买家申请未发货退款"
	if expiredGroup {
		if row.Status != hgCheckoutGroupPaid || row.Group == nil || row.Group.ExpireAt.After(time.Now().UTC()) || row.Group.Status == 2 {
			return nil
		}
		if row.Group.Status == 1 {
			if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceGroupFailSQL, row.groupID)); err != nil {
				return err
			}
			row.Group.Status = 3
		}
		reason = "拼单超时未成团"
	} else {
		if row.Status == hgCheckoutRefunding || row.Status == hgCheckoutRefunded {
			return nil
		}
		if row.Status != hgCheckoutPaid {
			return hgerrors.New(hgerrors.HGPaymentRefundNotAllowed)
		}
	}
	if row.payment != 2 || !hgValidFormalReference(row.externalID) {
		return ErrHGConflict
	}
	if err = s.hgScheduleRefund(ctx, tx, row, reason, 2); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *HGFormalCheckout) hgReconcileRefund(ctx context.Context, row hgFormalRow) error {
	if !hgID(row.refundID) || !hgValidFormalReference(row.externalID) {
		return ErrHGConflict
	}
	proof, err := s.cfg.Gateway.HGRefund(ctx, row.charge, row.refundID, row.externalID)
	if err != nil {
		return ErrHGPaymentUnavailable
	}
	if proof.Status == "PENDING" {
		return nil
	}
	if proof.Status != "REFUNDED" || proof.RefundID != row.refundID || !hgValidFormalReference(proof.ExternalID) ||
		!hgFormalProofMatches(row.charge, proof) {
		return hgerrors.New(hgerrors.HGPaymentCallbackInvalid)
	}
	tx, err := s.store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	locked, err := s.hgLockOrder(ctx, tx, row.OrderID, row.owner)
	if err != nil {
		return err
	}
	if locked.Status == hgCheckoutRefunded {
		return nil // 同一退款单已提交，不再次写账。
	}
	if locked.Status != hgCheckoutRefunding || locked.refundID != row.refundID || !hgFormalProofMatches(locked.charge, proof) {
		return ErrHGConflict
	}
	if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCheckoutRefundProofSQL, row.refundID, row.charge.PaymentID, row.AmountCent)); err != nil {
		return err
	}
	if err = s.hgReturnCoins(ctx, tx, locked); err != nil {
		return err
	}
	if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCheckoutRefundRefSQL, proof.ExternalID, row.OrderID)); err != nil {
		return err
	}
	if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCheckoutStateSQL, hgCheckoutRefunded, row.OrderID, hgCheckoutRefunding)); err != nil {
		return err
	}
	if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCheckoutTradeRefundSQL, 7, row.OrderID, 6)); err != nil {
		return err
	}
	return tx.Commit()
}

// HGCancel 请求取消本人待付单；已有渠道尝试时确认未付款后才释放库存和 M 币。
func (s *HGFormalCheckout) HGCancel(ctx context.Context, user, id string) (HGFormalOrderStatus, error) {
	if !s.hgEnabled() {
		return HGFormalOrderStatus{}, ErrHGPaymentUnavailable
	}
	if user == "" || !hgID(id) {
		return HGFormalOrderStatus{}, ErrHGInvalid
	}
	tx, err := s.store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return HGFormalOrderStatus{}, err
	}
	defer tx.Rollback()
	row, err := s.hgLockOrder(ctx, tx, id, user)
	if err != nil {
		return HGFormalOrderStatus{}, err
	}
	if row.Status != hgCheckoutPending {
		if row.Status == hgCheckoutClosed || (row.Closing && (row.Status == hgCheckoutRefunding || row.Status == hgCheckoutRefunded)) {
			return row.HGFormalOrderStatus, nil
		}
		return HGFormalOrderStatus{}, hgerrors.New(hgerrors.HGMallOrderStatusConflict)
	}
	if !row.Closing {
		if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCheckoutCloseSQL, id)); err != nil {
			return HGFormalOrderStatus{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return HGFormalOrderStatus{}, err
	}
	return s.HGRefresh(ctx, user, id)
}

// HGRefund 提交本人已确认未发货订单的全额退款；不接受指定退款金额。
func (s *HGFormalCheckout) HGRefund(ctx context.Context, user, id string) (HGFormalOrderStatus, error) {
	if !s.hgEnabled() {
		return HGFormalOrderStatus{}, ErrHGPaymentUnavailable
	}
	if user == "" || !hgID(id) {
		return HGFormalOrderStatus{}, ErrHGInvalid
	}
	if err := s.hgRequestRefund(ctx, user, id, false); err != nil {
		return HGFormalOrderStatus{}, err
	}
	return s.HGRefresh(ctx, user, id)
}
