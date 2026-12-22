package commerce

import (
	"net/http"

	q "MLC_GO/internal/pkg/mysql/queries"
	"MLC_GO/internal/response/hgerrors"
)

// HGSimRequestAfterSale 接收本人申请，金额与售后门禁由订单权威计算。
func (h *HGHandler) HGSimRequestAfterSale(w http.ResponseWriter, r *http.Request) {
	buyer, ok := h.hgSimUser(w, r)
	var input hgSimSaleInput
	if !ok || !hgDecodeLimit(w, r, &input, 4<<10) {
		return
	}
	if !hgSimCheckCommandKey(w, r, input.RequestID) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	view, err := h.simulation.hgSimRequestAfterSale(ctx, buyer, input)
	hgCheckoutResult(w, r, view, err)
}

// HGSimReadAfterSale 确认调用者是申请人后返回权威售后状态。
func (h *HGHandler) HGSimReadAfterSale(w http.ResponseWriter, r *http.Request) {
	buyer, ok := h.hgSimUser(w, r)
	if !ok {
		return
	}
	id := r.URL.Query().Get("afterSaleId")
	if !hgID(id) {
		hgError(w, r, hgerrors.New(hgerrors.HGCommonInvalidParam))
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	view, err := hgSimScanSale(h.simulation.db.QueryRowContext(ctx, q.HGSimBuyerSaleSQL, id, buyer))
	hgCheckoutResult(w, r, view, err)
}

// HGSimReviewAfterSale 经路由审核权限和店铺资格校验后提交审核或退货验收。
func (h *HGHandler) HGSimReviewAfterSale(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.hgSimUser(w, r)
	var input hgSimSaleReviewInput
	if !ok || !hgDecodeLimit(w, r, &input, 4<<10) {
		return
	}
	if !hgSimCheckCommandKey(w, r, input.RequestID) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	view, err := h.simulation.hgSimReviewAfterSale(ctx, actor, input)
	hgCheckoutResult(w, r, view, err)
}

// HGSimMerchantAfterSales 读取当前店铺有界售后列表。
func (h *HGHandler) HGSimMerchantAfterSales(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.hgSimUser(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	params := r.URL.Query()
	view, err := h.simulation.hgSimShopSalePage(ctx, actor, params.Get("shopId"), params.Get("cursor"))
	hgCheckoutResult(w, r, view, err)
}

// HGSimOpsAfterSale 供授权运营按工单精确核对状态；不返回买家理由和退货凭证。
func (h *HGHandler) HGSimOpsAfterSale(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.hgSimUser(w, r); !ok {
		return
	}
	id := r.URL.Query().Get("afterSaleId")
	if !hgID(id) {
		hgError(w, r, hgerrors.New(hgerrors.HGCommonInvalidParam))
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	view, err := hgSimScanSale(h.simulation.db.QueryRowContext(ctx, q.HGSimSaleReadSQL, id))
	view.Reason, view.ProofRef, view.ReviewNote = "", "", ""
	hgCheckoutResult(w, r, view, err)
}

func hgSimCheckCommandKey(w http.ResponseWriter, r *http.Request, key string) bool {
	if header := r.Header.Get("Idempotency-Key"); header != "" && header != key {
		hgError(w, r, hgerrors.New(hgerrors.HGCommonInvalidParam))
		return false
	}
	return true
}
