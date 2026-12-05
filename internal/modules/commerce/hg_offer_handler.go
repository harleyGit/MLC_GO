package commerce

import (
	resp "MLC_GO/internal/response"
	"net/http"
)

// HGOffers 返回店铺当前已审核的价格库存，不访问外部交易服务。
func (h *HGHandler) HGOffers(w http.ResponseWriter, r *http.Request) {
	actor, ok := hgAuth(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	result, err := h.service.HGOffers(ctx, actor, r.URL.Query().Get("productId"))
	if err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, result)
}

// HGBatchOffers 刷新现有 SKU 报价、停用状态或库存，所有变更按同一事务处理。
func (h *HGHandler) HGBatchOffers(w http.ResponseWriter, r *http.Request) {
	actor, ok := hgAuth(w, r)
	if !ok {
		return
	}
	var request HGOfferBatch
	if !hgDecode(w, r, &request) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	if err := h.service.HGBatchOffers(ctx, actor, request); err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, struct{}{})
}
