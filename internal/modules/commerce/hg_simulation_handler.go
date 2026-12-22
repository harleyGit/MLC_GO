package commerce

import (
	"net"
	"net/http"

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
	}{true, h.simulation.acceptNew})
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
	ctx, cancel := hgContext(r)
	defer cancel()
	challenge, err := h.simulation.hgCreateSimChallenge(ctx, actor, input)
	hgCheckoutResult(w, r, challenge, err)
}
