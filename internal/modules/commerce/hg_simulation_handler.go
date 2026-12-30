package commerce

import (
	"net"
	"net/http"

	"MLC_GO/internal/modules/trade"
	user "MLC_GO/internal/modules/user/middleware"
	auth "MLC_GO/internal/modules/user/service"
	resp "MLC_GO/internal/response"
)

// HGWithSimTrade 仅在启动期接入已经验证隔离环境和数据库登记的交易服务。
func (h *HGHandler) HGWithSimTrade(store *HGSimTradeStore) *HGHandler {
	h.simulation = store
	return h
}

// HGHasSimTrade 报告真实服务是否已装配，用于 HTTP 路由注册。
func (h *HGHandler) HGHasSimTrade() bool { return h != nil && h.simulation != nil }

func (h *HGHandler) hgSimUser(w http.ResponseWriter, r *http.Request) (string, bool) {
	if !h.HGHasSimTrade() {
		http.NotFound(w, r)
		return "", false
	}
	return hgAuth(w, r)
}

// HGSimCapabilities 返回当前模拟部署及新承诺开关；关闭新写入也允许查询存量。
func (h *HGHandler) HGSimCapabilities(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.hgSimUser(w, r); !ok {
		return
	}
	resp.SuccessResult(w, r, struct {
		Simulation bool `json:"simulation"` // 标识虚拟银行卡与交易只使用模拟资金。
		AcceptNew  bool `json:"acceptNew"`  // 是否接收新的模拟资产及交易承诺。
	}{true, h.simulation.acceptNew && h.simulation.channels.HGAllowsCard()})
}

// HGSimCardActivate 激活当前用户的一张虚拟卡；重复请求返回已激活的卡。
func (h *HGHandler) HGSimCardActivate(w http.ResponseWriter, r *http.Request) {
	user, ok := h.hgSimUser(w, r)
	if !ok || !hgDecodeLimit(w, r, &struct{}{}, 1024) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	card, err := h.simulation.HGActivateSimCard(ctx, user)
	hgCheckoutResult(w, r, card, err)
}

// HGSimCardRead 查询当前用户已登记的卡及可用模拟余额。
func (h *HGHandler) HGSimCardRead(w http.ResponseWriter, r *http.Request) {
	user, ok := h.hgSimUser(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	card, err := h.simulation.HGSimCard(ctx, user)
	hgCheckoutResult(w, r, card, err)
}

// HGSimCardLedger 读取卡所属用户账本的一侧分录，按服务端游标限页。
func (h *HGHandler) HGSimCardLedger(w http.ResponseWriter, r *http.Request) {
	user, ok := h.hgSimUser(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	page, err := h.simulation.HGSimCardEntries(ctx, user, r.URL.Query().Get("cardId"), r.URL.Query().Get("cursor"))
	hgCheckoutResult(w, r, page, err)
}

func (h *HGHandler) hgSimAuthenticatedActor(w http.ResponseWriter, r *http.Request) (hgSimActor, bool) {
	userID, ok := h.hgSimUser(w, r)
	if !ok {
		return hgSimActor{}, false
	}
	claims, ok := r.Context().Value(user.UserIDKey).(*auth.HGClaims)
	if !ok || claims == nil || claims.SessionID == "" {
		resp.FailTokenInvalid(w, r, "登录状态无效")
		return hgSimActor{}, false
	}
	source, _, _ := net.SplitHostPort(r.RemoteAddr)
	return hgSimActor{user: userID, session: claims.SessionID, device: claims.Device, ip: source}, true
}

// HGSimPINRead 返回本人 PIN 是否已设置及凭证版本，不返回密码、salt 或摘要。
func (h *HGHandler) HGSimPINRead(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.hgSimAuthenticatedActor(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	state, err := h.simulation.hgSimPINState(ctx, actor.user)
	hgCheckoutResult(w, r, state, err)
}

func (h *HGHandler) hgSimPINChange(w http.ResponseWriter, r *http.Request, reset bool) {
	actor, ok := h.hgSimAuthenticatedActor(w, r)
	var input hgSimPINInput
	if !ok || !hgDecodeLimit(w, r, &input, 2<<10) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	state, err := h.simulation.hgSetSimPIN(ctx, actor.user, input, reset)
	hgCheckoutResult(w, r, state, err)
}

// HGSimPINEnroll 仅强校验后的现有卡用户可首次设置独立支付密码。
func (h *HGHandler) HGSimPINEnroll(w http.ResponseWriter, r *http.Request) {
	h.hgSimPINChange(w, r, false)
}

// HGSimPINReset 用当前登录密码与 MFA 复核，原子吊销旧支付挑战。
func (h *HGHandler) HGSimPINReset(w http.ResponseWriter, r *http.Request) {
	h.hgSimPINChange(w, r, true)
}

// HGSimIssueChallenge 为可信 JWT 会话签发只绑定一次付款的一次性挑战，不扣款。
func (h *HGHandler) HGSimIssueChallenge(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.hgSimAuthenticatedActor(w, r)
	var input hgSimChallengeInput
	if !ok || !hgDecodeLimit(w, r, &input, 2<<10) {
		return
	}
	if key := r.Header.Get("Idempotency-Key"); key != "" && key != input.AttemptID {
		hgError(w, r, ErrHGInvalid)
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	challenge, err := h.simulation.hgCreateSimChallenge(ctx, actor, input)
	hgCheckoutResult(w, r, challenge, err)
}

// HGSimQuoteOrder 返回服务端报价，验证本人地址和 SKU 可售性。
func (h *HGHandler) HGSimQuoteOrder(w http.ResponseWriter, r *http.Request) {
	buyer, ok := h.hgSimUser(w, r)
	var input trade.HGSimQuoteInput
	if !ok || !hgDecodeLimit(w, r, &input, 2<<10) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	view, err := h.simulation.HGQuoteSimOrder(ctx, buyer, input)
	hgCheckoutResult(w, r, view, err)
}

// HGSimCreateOrder 消费一次报价及本次请求 ID，成功后返回唯一的订单与支付单。
func (h *HGHandler) HGSimCreateOrder(w http.ResponseWriter, r *http.Request) {
	buyer, ok := h.hgSimUser(w, r)
	var input trade.HGSimCreateInput
	if !ok || !hgDecodeLimit(w, r, &input, 4<<10) {
		return
	}
	if key := r.Header.Get("Idempotency-Key"); key != "" && key != input.RequestID {
		hgError(w, r, ErrHGInvalid)
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	view, err := h.simulation.HGCreateSimOrder(ctx, buyer, input)
	hgCheckoutResult(w, r, view, err)
}

// HGSimOrders 查询当前买家的有界列表。
func (h *HGHandler) HGSimOrders(w http.ResponseWriter, r *http.Request) {
	buyer, ok := h.hgSimUser(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	query := r.URL.Query()
	page, err := h.simulation.hgSimOrders(ctx, buyer, query.Get("status"), query.Get("cursor"), query.Get("orderId"))
	hgCheckoutResult(w, r, page, err)
}

// HGSimOrderDetail 返回当前买家权威订单与本人加密收货快照。
func (h *HGHandler) HGSimOrderDetail(w http.ResponseWriter, r *http.Request) {
	buyer, ok := h.hgSimUser(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	id := r.URL.Query().Get("orderId")
	view, err := h.simulation.HGSimOrder(ctx, buyer, id)
	if err != nil {
		hgError(w, r, err)
		return
	}
	address, err := h.simulation.hgSimReadAddress(ctx, buyer, id)
	hgCheckoutResult(w, r, struct {
		trade.HGSimOrderView              // 订单快照及权威版本。
		Address              hgSimAddress `json:"address"` // 仅本人详情返回的收货快照。
	}{view, address}, err)
}

// HGSimOrderRequest 查询同一买家建单请求已提交的权威结果。
func (h *HGHandler) HGSimOrderRequest(w http.ResponseWriter, r *http.Request) {
	buyer, ok := h.hgSimUser(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	view, err := h.simulation.hgSimOrderByRequest(ctx, buyer, r.URL.Query().Get("requestId"))
	hgCheckoutResult(w, r, view, err)
}

// HGSimCancelOrder 仅关闭尚未支付的本人订单并归还一次库存。
func (h *HGHandler) HGSimCancelOrder(w http.ResponseWriter, r *http.Request) {
	buyer, ok := h.hgSimUser(w, r)
	var input struct {
		OrderID string `json:"orderId"` // 仅允许当前买家的模拟订单。
	}
	if !ok || !hgDecodeLimit(w, r, &input, 1024) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	view, err := h.simulation.HGCancelSimOrder(ctx, buyer, input.OrderID)
	hgCheckoutResult(w, r, view, err)
}

// HGSimConfirmReceipt 接受本人对有效签收的确认；结算状态由权威订单响应独立展示。
func (h *HGHandler) HGSimConfirmReceipt(w http.ResponseWriter, r *http.Request) {
	buyer, ok := h.hgSimUser(w, r)
	var input struct {
		OrderID string `json:"orderId"`        // 本人虚拟卡订单。
		Version uint64 `json:"version,string"` // 买家确认弹窗使用的订单权威版本。
	}
	if !ok || !hgDecodeLimit(w, r, &input, 1024) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	if err := h.simulation.hgSimConfirmReceipt(ctx, buyer, input.OrderID, input.Version, false); err != nil {
		hgError(w, r, err)
		return
	}
	view, err := h.simulation.HGSimOrder(ctx, buyer, input.OrderID)
	hgCheckoutResult(w, r, view, err)
}

// HGSimMerchantSettlements 只向已授权店主提供当前店铺真实结算流水。
func (h *HGHandler) HGSimMerchantSettlements(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.hgSimUser(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	params := r.URL.Query()
	view, err := h.simulation.hgSimMerchantSettlements(ctx, actor, params.Get("shopId"), params.Get("cursor"))
	hgCheckoutResult(w, r, view, err)
}

// HGSimCashier 返回当前买家支付事实、卡状态和所需认证，无支付副作用。
func (h *HGHandler) HGSimCashier(w http.ResponseWriter, r *http.Request) {
	buyer, ok := h.hgSimUser(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	view, err := h.simulation.hgSimCashier(ctx, buyer, r.URL.Query().Get("paymentId"))
	hgCheckoutResult(w, r, view, err)
}

// HGSimPaymentStatus 从权威主库读已提交状态，避免网络异常后自动再次扣款。
func (h *HGHandler) HGSimPaymentStatus(w http.ResponseWriter, r *http.Request) {
	buyer, ok := h.hgSimUser(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	view, err := h.simulation.hgSimPaymentView(ctx, buyer, r.URL.Query().Get("paymentId"))
	hgCheckoutResult(w, r, view, err)
}

// HGSimPaymentAttempt 仅本人查询确定的原尝试结果，无记录代表尚未找到持久事实。
func (h *HGHandler) HGSimPaymentAttempt(w http.ResponseWriter, r *http.Request) {
	buyer, ok := h.hgSimUser(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	view, err := h.simulation.hgSimAttemptView(ctx, buyer, r.URL.Query().Get("paymentId"), r.URL.Query().Get("attemptId"))
	hgCheckoutResult(w, r, view, err)
}

// HGSimConfirmPayment 核对原授权以及权威支付结果后，原子确认虚拟卡付款。
func (h *HGHandler) HGSimConfirmPayment(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.hgSimAuthenticatedActor(w, r)
	var input hgSimConfirmInput
	if !ok || !hgDecodeLimit(w, r, &input, 2<<10) {
		return
	}
	if key := r.Header.Get("Idempotency-Key"); key != "" && key != input.AttemptID {
		hgError(w, r, ErrHGInvalid)
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	view, err := h.simulation.hgConfirmSimPayment(ctx, actor, input)
	hgCheckoutResult(w, r, view, err)
}
