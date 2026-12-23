package commerce

import (
	config "MLC_GO/internal/pkg/config"
	q "MLC_GO/internal/pkg/mysql/queries"
	resp "MLC_GO/internal/response"
	"context"
	"net/http"
)

// HGCheckoutCapabilities 只报告已正式装配的能力。未装配不查库、不建待付单。
func (h *HGHandler) HGCheckoutCapabilities(w http.ResponseWriter, r *http.Request) {
	if !config.IsCommerceFormalEnvironment() {
		http.NotFound(w, r)
		return
	}
	if _, ok := hgAuth(w, r); !ok {
		return
	}
	enabled := h.formal.hgEnabled()
	hgChannel := ""
	if enabled {
		hgChannel = h.formal.cfg.Channel
	}
	resp.SuccessResult(w, r, struct {
		Enabled bool   `json:"enabled"`           // 有匹配的正式渠道时才为 true。
		Coins   bool   `json:"coins"`             // 已配置正式抵扣比例时可选 M 币。
		Channel string `json:"channel,omitempty"` // 部署已装配的 WECHAT 或 ALIPAY，关闭时省略。
	}{enabled, enabled && h.formal.cfg.CoinsPerCent > 0, hgChannel})
}

func (h *HGHandler) hgCheckoutUser(w http.ResponseWriter, r *http.Request) (string, bool) {
	if !config.IsCommerceFormalEnvironment() {
		http.NotFound(w, r)
		return "", false
	}
	user, ok := hgAuth(w, r)
	if !ok {
		return "", false
	}
	if !h.formal.hgEnabled() {
		hgError(w, r, ErrHGPaymentUnavailable)
		return "", false
	}
	return user, true
}

func (h *HGHandler) hgCheckoutOrder(w http.ResponseWriter, r *http.Request, create bool) {
	user, ok := h.hgCheckoutUser(w, r)
	if !ok {
		return
	}
	var input HGFormalOrderRequest
	if !hgDecodeLimit(w, r, &input, 8<<10) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	if create {
		val, err := h.formal.HGCreateOrder(ctx, user, input)
		hgCheckoutResult(w, r, val, err)
		return
	}
	val, err := h.formal.HGPreview(ctx, user, input)
	hgCheckoutResult(w, r, val, err)
}

// HGCheckoutPreview 在 pre/prod 由服务端重算报价，不写订单和钱包。
func (h *HGHandler) HGCheckoutPreview(w http.ResponseWriter, r *http.Request) {
	h.hgCheckoutOrder(w, r, false)
}

// HGCheckoutCreate 以明确确认的正文和幂等键建正式订单，不自动调用外部渠道。
func (h *HGHandler) HGCheckoutCreate(w http.ResponseWriter, r *http.Request) {
	h.hgCheckoutOrder(w, r, true)
}

// HGCheckoutOrders 只读取本人正式订单，按内部 ID 有界分页。
func (h *HGHandler) HGCheckoutOrders(w http.ResponseWriter, r *http.Request) {
	user, ok := h.hgCheckoutUser(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	page, err := h.formal.store.hgOrderPage(ctx, user, r.URL.Query().Get("cursor"), q.HGCommerceFormalBuyerPageSQL)
	hgCheckoutResult(w, r, page, err)
}

// HGCheckoutDetail 不访问支付渠道，仅查询本人已持久化状态。
func (h *HGHandler) HGCheckoutDetail(w http.ResponseWriter, r *http.Request) {
	user, ok := h.hgCheckoutUser(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	order, err := h.formal.HGStatus(ctx, user, r.URL.Query().Get("orderId"))
	hgCheckoutResult(w, r, order, err)
}

// HGCheckoutGroups 查询已支付开团且仍有名额的公开进度。
func (h *HGHandler) HGCheckoutGroups(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.hgCheckoutUser(w, r); !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	groups, err := h.formal.HGGroups(ctx, r.URL.Query().Get("productId"), r.URL.Query().Get("skuId"))
	hgCheckoutResult(w, r, groups, err)
}

func (h *HGHandler) hgCheckoutAction(w http.ResponseWriter, r *http.Request, action func(context.Context, string, string) (any, error)) {
	user, ok := h.hgCheckoutUser(w, r)
	if !ok {
		return
	}
	var input struct {
		OrderID string `json:"orderId"` // 仅允许操作本人正式订单 ID。
	}
	if !hgDecodeLimit(w, r, &input, 1024) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	val, err := action(ctx, user, input.OrderID)
	hgCheckoutResult(w, r, val, err)
}

func hgCheckoutResult(w http.ResponseWriter, r *http.Request, value any, err error) {
	if err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, value)
}

// HGCheckoutStart 返回经过白名单校验的正式渠道付款页，未确认付款前不能发货。
func (h *HGHandler) HGCheckoutStart(w http.ResponseWriter, r *http.Request) {
	h.hgCheckoutAction(w, r, func(ctx context.Context, user, id string) (any, error) {
		redirect, err := h.formal.HGStart(ctx, user, id)
		return struct {
			RedirectURL string `json:"redirectURL"` // 白名单正式托管收款 HTTPS 地址。
		}{redirect}, err
	})
}

// HGCheckoutRefresh 由服务端向渠道查证，买家请求不得提供支付结果。
func (h *HGHandler) HGCheckoutRefresh(w http.ResponseWriter, r *http.Request) {
	h.hgCheckoutAction(w, r, func(ctx context.Context, user, id string) (any, error) { return h.formal.HGRefresh(ctx, user, id) })
}

// HGCheckoutCancel 关闭本人待付单，渠道状态未知时等待补偿任务。
func (h *HGHandler) HGCheckoutCancel(w http.ResponseWriter, r *http.Request) {
	h.hgCheckoutAction(w, r, func(ctx context.Context, user, id string) (any, error) { return h.formal.HGCancel(ctx, user, id) })
}

// HGCheckoutRefund 本人未发货订单申请原路全额退款，金额来自订单。
func (h *HGHandler) HGCheckoutRefund(w http.ResponseWriter, r *http.Request) {
	h.hgCheckoutAction(w, r, func(ctx context.Context, user, id string) (any, error) { return h.formal.HGRefund(ctx, user, id) })
}
