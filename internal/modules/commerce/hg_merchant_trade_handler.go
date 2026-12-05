package commerce

import (
	resp "MLC_GO/internal/response"
	"net/http"
)

// HGMerchantPlans 读取本人已批准店铺的可用权益方案。
func (h *HGHandler) HGMerchantPlans(w http.ResponseWriter, r *http.Request) {
	actor, ok := hgAuth(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	items, err := h.service.HGPlans(ctx, actor)
	if err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, items)
}

// HGSaveMerchantPlan 为本人店铺保存会员方案的下一版本。
func (h *HGHandler) HGSaveMerchantPlan(w http.ResponseWriter, r *http.Request) {
	actor, ok := hgAuth(w, r)
	if !ok {
		return
	}
	var input HGMemberPlan
	if !hgDecode(w, r, &input) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	item, err := h.service.HGSavePlan(ctx, actor, input)
	if err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, item)
}

// HGCart 返回有界的本人购物车。
func (h *HGHandler) HGCart(w http.ResponseWriter, r *http.Request) {
	actor, ok := hgAuth(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	items, err := h.service.HGCart(ctx, actor)
	if err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, items)
}

// HGSetCart 设置本人购物车的一款 SKU，不预占库存。
func (h *HGHandler) HGSetCart(w http.ResponseWriter, r *http.Request) {
	actor, ok := hgAuth(w, r)
	if !ok {
		return
	}
	var input HGCartRequest
	if !hgDecode(w, r, &input) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	if err := h.service.HGSetCart(ctx, actor, input); err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, struct{}{})
}

// HGMyMemberships 读取本人在隔离模拟渠道产生的权益。
func (h *HGHandler) HGMyMemberships(w http.ResponseWriter, r *http.Request) {
	if !h.hgDebugTrading(w, r) {
		return
	}
	actor, ok := hgAuth(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	items, err := h.orders.HGMemberships(ctx, actor)
	if err != nil {
		hgError(w, r, err)
		return
	}
	resp.SuccessResult(w, r, items)
}
