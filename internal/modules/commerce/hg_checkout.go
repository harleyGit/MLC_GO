package commerce

import (
	coin "MLC_GO/internal/modules/coin/repository"
	config "MLC_GO/internal/pkg/config"
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"MLC_GO/internal/response/hgerrors"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	HGFormalChannelWeChat = "WECHAT" // 微信支付，只有对应正式适配器就绪后才能发起。
	HGFormalChannelAlipay = "ALIPAY" // 支付宝，订单创建时冻结渠道和商户号。
)

// HGFormalGateway 是正式收款渠道接口。实现者必须查询或验签渠道事实，不能转发客户端自报的成功。
// 同一 PaymentID、RefundID 必须能安全重放；Close=true 只有在确认不可能再扣款时才可返回 CLOSED。
// 支付截止时间、商户、币种及金额须在渠道侧校验；方法不得在 MySQL 事务内调用。
type HGFormalGateway interface {
	HGStart(ctx context.Context, charge HGFormalCharge) (string, error)
	HGCheck(ctx context.Context, charge HGFormalCharge, close bool) (HGFormalProof, error)
	HGRefund(ctx context.Context, charge HGFormalCharge, refundID, externalPaymentID string) (HGFormalProof, error)
}

// HGFormalCharge 是发送给受信渠道的固定支付指令，不包含买家地址或充值账户。
type HGFormalCharge struct {
	PaymentID  string    // 履约侧稳定支付标识，渠道幂等键。
	OrderID    string    // 统一交易业务标识。
	Channel    string    // ALIPAY 或 WECHAT，与订单绑定，禁止切换。
	MerchantID string    // 渠道签约商户标识，不是店铺或前端传参。
	Currency   string    // 固定 CNY。
	AmountCent int64     // 须支付或全额退回的现金分数，不含抵扣币。
	ExpireAt   time.Time // 不允许超过该 UTC 时间发起支付。
}

// HGFormalProof 是已认证渠道返回的收款或退款结果，由服务端再次核对。
type HGFormalProof struct {
	Status     string    // PENDING、PAID、CLOSED 或 REFUNDED；终态须由渠道确认。
	PaymentID  string    // 渠道回传的本方支付标识。
	RefundID   string    // 退款结果对应的本方退款单；非退款为空。
	ExternalID string    // 实际渠道交易或退款号，收款或退款成功时必填。
	Channel    string    // 渠道事实的来源。
	MerchantID string    // 渠道事实的签约商户。
	Currency   string    // 应与固定 CNY 金额匹配。
	AmountCent int64     // 渠道实际发生额，人民币分。
	PaidAt     time.Time // 已收款事件中的渠道 UTC 时间，其他状态不用。
}

// HGFormalCheckoutConfig 仅由部署装配提供；没有适配器时正式路由关闭，不用模拟渠道替代。
type HGFormalCheckoutConfig struct {
	Gateway       HGFormalGateway // 受信渠道适配器；nil 表示不启用。
	Channel       string          // ALIPAY 或 WECHAT。
	MerchantID    string          // 渠道商户 ID；不来自请求。
	RedirectHost  string          // 渠道托管付款页的 HTTPS 主机白名单，不含路径。
	CoinsPerCent  uint64          // 一分钱需用的整枚 M 币数；0 禁用。
	CoinCapBPS    int64           // M 币抵扣占小计上限，万分比；0 禁用。
	GroupMembers  uint8           // 成团人数 2–10；0 表示沿用默认二人团。
	GroupLifetime time.Duration   // 开团窗口 15 分钟至 24 小时；0 表示 24 小时。
}

// HGFormalCheckout 编排同库结算，唯一正式渠道由部署注入。
type HGFormalCheckout struct {
	store *HGOrderStore          // 共用统一订单和库存连接池。
	coins *coin.HGRepository     // 同事务使用钱包、lot、流水和资产 Outbox。
	cfg   HGFormalCheckoutConfig // 只读渠道与交易策略，启动后不改。
}

// HGNewFormalCheckout 在环境匹配且提供适配器时才装配，不直接发起任何网络请求。
func HGNewFormalCheckout(db *sql.DB, topic string, cfg HGFormalCheckoutConfig) (*HGFormalCheckout, error) {
	if !config.IsCommerceFormalEnvironment() || cfg.Gateway == nil {
		return nil, nil
	}
	if cfg.GroupMembers == 0 {
		cfg.GroupMembers = 2
	}
	if cfg.GroupLifetime == 0 {
		cfg.GroupLifetime = 24 * time.Hour
	}
	origin, err := url.Parse("https://" + cfg.RedirectHost)
	if db == nil || topic == "" || (cfg.Channel != HGFormalChannelAlipay && cfg.Channel != HGFormalChannelWeChat) ||
		!hgID(cfg.MerchantID) || err != nil || origin.Host != cfg.RedirectHost || !strings.Contains(origin.Hostname(), ".") ||
		origin.User != nil || origin.Path != "" || origin.RawQuery != "" || origin.Fragment != "" ||
		cfg.GroupMembers < 2 || cfg.GroupMembers > 10 || cfg.GroupLifetime < 15*time.Minute || cfg.GroupLifetime > 24*time.Hour ||
		(cfg.CoinsPerCent == 0) != (cfg.CoinCapBPS == 0) || cfg.CoinsPerCent > 10000 || cfg.CoinCapBPS < 0 || cfg.CoinCapBPS > 10000 {
		return nil, errors.New("正式人民币支付渠道或结算策略配置无效")
	}
	return &HGFormalCheckout{store: HGNewOrderStore(db), coins: coin.NewHGRepository(db, topic), cfg: cfg}, nil
}

// HGFormalOrderRequest 是正式实物单买或拼单的幂等结算协议。
type HGFormalOrderRequest struct {
	HGReserveRequest
	PurchaseType string `json:"purchaseType"`          // single、group_create、group_join；拼单每人一件。
	GroupID      string `json:"groupId,omitempty"`     // 仅参团需要，必须与商品及 SKU 一致。
	RedeemCoins  uint64 `json:"redeemCoins,omitempty"` // 买家确认扣除的整枚币数，以正式报价返回值为准。
}

// HGFormalQuote 返回固定服务端报价；试算不冻结 M 币或库存。
type HGFormalQuote struct {
	HGOrderQuote
	RedeemCoins      uint64 `json:"redeemCoins"`      // 目前允许扣减的整枚 M 币；不舍入为多扣。
	CoinDiscountCent int64  `json:"coinDiscountCent"` // 已从 totalCent 扣除的现金分数。
}

// HGFormalGroup 只公开团名额与固定成交价，不返回买家数据。
type HGFormalGroup struct {
	ID        string    `json:"groupId"`       // 团业务标识。
	ProductID string    `json:"productId"`     // 该团固定商品。
	SKUID     string    `json:"skuId"`         // 该团固定规格。
	UnitCent  int64     `json:"unitCent"`      // 固定拼单价，人民币分。
	Target    uint8     `json:"targetMembers"` // 达标所需独立买家数。
	Held      uint8     `json:"heldMembers"`   // 包含待付占位的总名额。
	Paid      uint8     `json:"paidMembers"`   // 已核验收款人数。
	Status    uint8     `json:"status"`        // 1招募、2达标、3超时失败。
	ExpireAt  time.Time `json:"expireAt"`      // UTC 成团截止时间。
}

type hgFormalReservation struct {
	checkout *HGFormalCheckout    // 正式配置及事务钱包。
	req      HGFormalOrderRequest // 经规范化后的结算意图。
	group    HGFormalGroup        // 加入已存在的团时读到快照。
}

func hgFormalValid(r HGFormalOrderRequest) bool {
	return hgReserveValid(r.HGReserveRequest) && !r.Membership && !r.ApplyMember && r.PreviewCoins == 0 &&
		r.RedeemCoins <= coin.HGMaxMallMutationAmount &&
		((r.PurchaseType == "single" && r.GroupID == "") ||
			(r.Quantity == 1 && ((r.PurchaseType == "group_create" && r.GroupID == "") ||
				(r.PurchaseType == "group_join" && hgID(r.GroupID)))))
}

func hgScanFormalGroup(row interface{ Scan(...any) error }) (HGFormalGroup, error) {
	var group HGFormalGroup
	err := row.Scan(&group.ID, &group.ProductID, &group.SKUID, &group.UnitCent, &group.Target, &group.Held, &group.Paid, &group.Status, &group.ExpireAt)
	return group, err
}

func (r *hgFormalReservation) hgLock(ctx context.Context, tx *sql.Tx, user string) error {
	if r.req.GroupID != "" {
		var err error
		r.group, err = hgScanFormalGroup(tx.QueryRowContext(ctx, q.HGCommerceGroupLockSQL, r.req.GroupID))
		if errors.Is(err, sql.ErrNoRows) {
			return hgerrors.New(hgerrors.HGMallGroupBuyExpired)
		}
		if err != nil {
			return err
		}
	}
	return hgLockBuyer(ctx, tx, user)
}

func (r *hgFormalReservation) hgQuote(ctx context.Context, db hgTemplateQuerier, user string, confirm bool) (HGOrderQuote, int64, error) {
	req := r.req
	query := q.HGCommerceOrderQuoteSQL
	if req.PurchaseType == "group_create" {
		query = q.HGCommerceGroupQuoteSQL
	}
	if req.GroupID != "" {
		g := r.group
		if g.ProductID != req.ProductID || g.SKUID != req.SKUID || g.Status != 1 || !g.ExpireAt.After(time.Now().UTC()) || g.Paid == 0 {
			return HGOrderQuote{}, 0, hgerrors.New(hgerrors.HGMallGroupBuyExpired)
		}
		if g.Held >= g.Target {
			return HGOrderQuote{}, 0, hgerrors.New(hgerrors.HGMallGroupBuyFull)
		}
	}
	quote, err := hgQuoteScan(db.QueryRowContext(ctx, query, req.SKUID, req.ProductID), req.HGReserveRequest)
	if errors.Is(err, sql.ErrNoRows) {
		return quote, 0, ErrHGStock
	}
	if err != nil {
		return quote, 0, err
	}
	if req.GroupID != "" {
		quote.UnitCent, quote.TotalCent = r.group.UnitCent, r.group.UnitCent // 名额与开团价格一起冻结，每人一件。
	}
	if confirm {
		var atLimit bool
		if err = db.QueryRowContext(ctx, q.HGCommerceCheckoutLimitSQL, user).Scan(&atLimit); err != nil {
			return quote, 0, err
		}
		if atLimit {
			return quote, 0, hgerrors.New(hgerrors.HGMallPurchaseLimitExceeded)
		}
		if req.GroupID != "" {
			if err = db.QueryRowContext(ctx, q.HGCommerceGroupEnrollmentLimitSQL, req.GroupID).Scan(&atLimit); err != nil {
				return quote, 0, err
			}
			if atLimit {
				return quote, 0, hgerrors.New(hgerrors.HGMallGroupBuyFull)
			}
		}
	}
	if req.RedeemCoins == 0 {
		return quote, 0, nil
	}
	rate, capBPS := r.checkout.cfg.CoinsPerCent, r.checkout.cfg.CoinCapBPS
	if rate == 0 {
		return quote, 0, ErrHGPaymentUnavailable
	}
	var balance uint64
	err = db.QueryRowContext(ctx, q.SelectCoinWalletSQL, user).Scan(&balance)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return quote, 0, err
	}
	maxCents := min(quote.TotalCent*capBPS/10000, quote.TotalCent-1)
	discount := min(int64(min(balance, req.RedeemCoins)/rate), maxCents)
	if confirm && uint64(discount)*rate != req.RedeemCoins {
		if balance < req.RedeemCoins {
			return quote, 0, hgerrors.New(hgerrors.HGWalletBalanceInsufficient)
		}
		return quote, 0, ErrHGConflict
	}
	quote.TotalCent -= discount
	quote.CoinBalance = strconv.FormatUint(balance, 10)
	return quote, discount, nil
}

func (r *hgFormalReservation) hgWrite(ctx context.Context, tx *sql.Tx, user, order string, expiry time.Time, quote HGOrderQuote, discount int64) error {
	group := r.req.GroupID
	if r.req.PurchaseType == "group_create" {
		group = util.GenerateBusinessID("COMGRP")
		groupEnd := time.Now().UTC().Truncate(time.Millisecond).Add(r.checkout.cfg.GroupLifetime)
		if _, err := tx.ExecContext(ctx, q.HGCommerceGroupCreateSQL, group, r.req.ProductID, r.req.SKUID, quote.UnitCent, r.checkout.cfg.GroupMembers, groupEnd); err != nil {
			return err
		}
	} else if group != "" {
		if err := hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceGroupHoldSQL, group)); err != nil {
			return err
		}
	}
	var debitID uint64
	if r.req.RedeemCoins > 0 {
		asset, err := r.checkout.coins.HGMarketTx(ctx, tx, "debit", user, order, r.req.RedeemCoins, 0)
		if errors.Is(err, coin.ErrHGInsufficientBalance) || errors.Is(err, coin.ErrHGBusinessLimit) {
			return hgerrors.New(hgerrors.HGWalletBalanceInsufficient)
		}
		if err != nil {
			return err
		}
		debitID = asset.TransactionID
	}
	if err := hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCheckoutModeSQL, order)); err != nil {
		return err
	}
	// 一单只准备一次 HOSTED 尝试，直到 buyer 启动渠道前没有外部付款。
	id := util.GenerateBusinessID("COMPAY")
	sum := sha256.Sum256([]byte(id))
	if _, err := tx.ExecContext(ctx, q.HGCommerceCheckoutPaymentSQL, id, order, user, id, hex.EncodeToString(sum[:]), quote.TotalCent,
		r.checkout.cfg.MerchantID, r.checkout.cfg.Channel, expiry); err != nil {
		return err
	}
	return hgDBError(hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceCheckoutInsertSQL, order, user, id, group, r.req.RedeemCoins, discount, debitID, expiry)))
}

// HGPreview 仅计算指定买家实物正式报价和可抵扣额度。
func (s *HGFormalCheckout) HGPreview(ctx context.Context, user string, req HGFormalOrderRequest) (HGFormalQuote, error) {
	if !s.hgEnabled() {
		return HGFormalQuote{}, ErrHGPaymentUnavailable
	}
	req.ExpectedCent, req.RequestID = 1, "preview" // 试算不需要调用者提供订单幂等数据。
	if user == "" || !hgFormalValid(req) {
		return HGFormalQuote{}, ErrHGInvalid
	}
	reserve := hgFormalReservation{checkout: s, req: req}
	if req.GroupID != "" {
		var err error
		reserve.group, err = hgScanFormalGroup(s.store.db.QueryRowContext(ctx, q.HGCommerceGroupGetSQL, req.GroupID))
		if errors.Is(err, sql.ErrNoRows) {
			return HGFormalQuote{}, hgerrors.New(hgerrors.HGMallGroupBuyExpired)
		}
		if err != nil {
			return HGFormalQuote{}, err
		}
	}
	quote, discount, err := reserve.hgQuote(ctx, s.store.db, user, false)
	if err != nil {
		return HGFormalQuote{}, err
	}
	if quote.Available < int64(req.Quantity) {
		return HGFormalQuote{}, hgerrors.Wrap(hgerrors.HGMallStockInsufficient, ErrHGStock)
	}
	return HGFormalQuote{HGOrderQuote: quote, RedeemCoins: uint64(discount) * s.cfg.CoinsPerCent, CoinDiscountCent: discount}, nil
}

// HGCreateOrder 在正式路径预留库存、扣抵扣币和建待支付单，不主动调用外部支付。
func (s *HGFormalCheckout) HGCreateOrder(ctx context.Context, user string, req HGFormalOrderRequest) (HGFormalOrderStatus, error) {
	if !s.hgEnabled() {
		return HGFormalOrderStatus{}, ErrHGPaymentUnavailable
	}
	if user == "" || !hgFormalValid(req) {
		return HGFormalOrderStatus{}, ErrHGInvalid
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return HGFormalOrderStatus{}, err
	}
	hash := sha256.Sum256(raw)
	order, err := s.store.hgReserve(ctx, user, req.HGReserveRequest, hash, &hgFormalReservation{checkout: s, req: req})
	if err != nil {
		return HGFormalOrderStatus{}, err
	}
	return s.HGStatus(ctx, user, order.OrderID)
}

// HGGroups 按商品和 SKU 查询最多 20 个还能参加的正式拼单。
func (s *HGFormalCheckout) HGGroups(ctx context.Context, product, sku string) ([]HGFormalGroup, error) {
	if !s.hgEnabled() {
		return nil, ErrHGPaymentUnavailable
	}
	if !hgID(product) || !hgID(sku) {
		return nil, ErrHGInvalid
	}
	rows, err := s.store.db.QueryContext(ctx, q.HGCommerceGroupsSQL, product, sku)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := make([]HGFormalGroup, 0, 10)
	for rows.Next() {
		group, err := hgScanFormalGroup(rows)
		if err != nil {
			return nil, err
		}
		groups = append(groups, group)
	}
	return groups, rows.Err()
}
