package commerce

import (
	resp "MLC_GO/internal/response"
	"net/http"
)

// HGSKUOptions 返回当前公开商品的选项矩阵及非精确库存状态。
func (h *HGHandler) HGSKUOptions(w http.ResponseWriter, r *http.Request) {
	actor, ok := hgAuth(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	result, err := h.service.HGPublicSKUOptions(ctx, actor, r.URL.Query().Get("productId"))
	if err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, result)
}

// HGBanProduct 使用现有商城平台审核权与受控业务状态永久撤回商品。
func (h *HGHandler) HGBanProduct(w http.ResponseWriter, r *http.Request) {
	actor, ok := hgAuth(w, r)
	if !ok {
		return
	}
	var input struct {
		ProductID string `json:"productId"` // 需要封禁的商品业务 ID。
		Reason    string `json:"reason"`    // 必填的运营审计原因，不返回消费者。
	}
	if !hgDecode(w, r, &input) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	if err := h.service.HGBanProduct(ctx, actor, input.ProductID, input.Reason); err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, struct{}{})
}
