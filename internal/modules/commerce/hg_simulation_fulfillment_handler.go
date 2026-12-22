package commerce

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"MLC_GO/internal/modules/trade"
	q "MLC_GO/internal/pkg/mysql/queries"
	"MLC_GO/internal/response/hgerrors"
)

// HGSimMerchantOrders 只为当前店主读取本店已支付订单及可执行动作。
func (h *HGHandler) HGSimMerchantOrders(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.hgSimUser(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	params := r.URL.Query()
	page, err := h.simulation.hgSimMerchantOrders(ctx, h.simulation.shopIAM, actor, params.Get("shopId"),
		params.Get("status"), params.Get("cursor"), params.Get("orderId"))
	hgCheckoutResult(w, r, page, err)
}

// HGSimMerchantOrderDetail 返回本店当前订单摘要，默认不读取或返回收件信息。
func (h *HGHandler) HGSimMerchantOrderDetail(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.hgSimUser(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	params := r.URL.Query()
	row, err := h.simulation.hgSimMerchantOrder(ctx, actor, params.Get("shopId"), params.Get("orderId"))
	if err != nil {
		hgError(w, r, err)
		return
	}
	canShip, err := hgSimShopCanShip(ctx, h.simulation.shopIAM, actor, row.ShopID)
	hgCheckoutResult(w, r, hgSimMerchantView(row, canShip), err)
}

// HGSimFulfillmentAction 由固定路由绑定打包、预约、取消或手工录单；客户端无法提交目标状态。
func (h *HGHandler) HGSimFulfillmentAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, ok := h.hgSimUser(w, r)
		var input hgSimFulfillmentInput
		if !ok || !hgDecodeLimit(w, r, &input, 4<<10) {
			return
		}
		if key := r.Header.Get("Idempotency-Key"); key != "" && key != input.RequestID {
			hgError(w, r, hgerrors.New(hgerrors.HGCommonInvalidParam))
			return
		}
		ctx, cancel := hgContext(r)
		defer cancel()
		result, err := h.simulation.hgSimFulfill(ctx, actor, action, input)
		hgCheckoutResult(w, r, result, err)
	}
}

// HGSimMerchantReceiver 审计后解封已付款、未揽收且未冻结的本店收货信息。
func (h *HGHandler) HGSimMerchantReceiver(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.hgSimUser(w, r)
	var input struct {
		ShopID  string `json:"shopId"`  // 当前店主选择的已审核店铺。
		OrderID string `json:"orderId"` // 处在可履约期的本店已付款单。
	}
	if !ok || !hgDecodeLimit(w, r, &input, 1024) {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	address, err := h.simulation.hgSimMerchantReceiver(ctx, actor, input.ShopID, input.OrderID)
	hgCheckoutResult(w, r, address, err)
}

type hgSimPickupPointView struct {
	ShopID string `json:"shopId"` // 权威店铺业务 ID；每店一个模拟取件点。
	Label  string `json:"label"`  // 模拟仓库名称；空表示尚未登记。
}

// HGSimPickupPoint 读取或保存当前店铺的默认模拟取件点。
func (h *HGHandler) HGSimPickupPoint(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.hgSimUser(w, r)
	if !ok {
		return
	}
	ctx, cancel := hgContext(r)
	defer cancel()
	view := hgSimPickupPointView{ShopID: r.URL.Query().Get("shopId")}
	if r.Method == http.MethodPost {
		if !hgDecodeLimit(w, r, &view, 2048) {
			return
		}
		if !hgText(view.Label, 100, true) {
			hgError(w, r, hgerrors.New(hgerrors.HGCommonInvalidParam))
			return
		}
	}
	if err := hgSimRequireShop(ctx, h.simulation.db, actor, view.ShopID); err != nil {
		hgError(w, r, err)
		return
	}
	if r.Method == http.MethodPost {
		_, err := h.simulation.db.ExecContext(ctx, q.HGSimSavePickupPointSQL, view.ShopID, view.Label)
		hgCheckoutResult(w, r, view, err)
		return
	}
	err := h.simulation.db.QueryRowContext(ctx, q.HGSimPickupPointSQL, view.ShopID).Scan(&view.Label)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	hgCheckoutResult(w, r, view, err)
}

// HGSimLogisticsHandler 由固定路由选择本人、已授权本店或模拟承运商读取范围。
func (h *HGHandler) HGSimLogisticsHandler(audience string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, ok := h.hgSimUser(w, r)
		if !ok {
			return
		}
		ctx, cancel := hgContext(r)
		defer cancel()
		params := r.URL.Query()
		id := params.Get("orderId")
		if !hgID(id) {
			hgError(w, r, hgerrors.New(hgerrors.HGCommonInvalidParam))
			return
		}
		var row hgSimOrderRow
		var err error
		switch audience {
		case "buyer":
			row, err = hgSimScanOrder(h.simulation.db.QueryRowContext(ctx, q.HGSimOwnerOrderSQL, id, actor, actor))
		case "merchant":
			row, err = h.simulation.hgSimMerchantOrder(ctx, actor, params.Get("shopId"), id)
		case "carrier":
			row, err = hgSimOrderRowByID(ctx, h.simulation.db, id)
		}
		if errors.Is(err, sql.ErrNoRows) || err == nil && row.PaymentStatus != trade.HGSimPaid {
			err = hgerrors.New(hgerrors.HGMallOrderNotFound)
		}
		if err != nil {
			hgError(w, r, err)
			return
		}
		view, err := h.simulation.hgSimLogistics(ctx, row, audience+":"+actor, params.Get("cursor"), audience != "buyer")
		hgCheckoutResult(w, r, view, err)
	}
}

// HGSimTrackingHandler 用专用路由权限接受模拟轨迹；渠道回调另外验证带时效的原始正文签名。
func (h *HGHandler) HGSimTrackingHandler(signed bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, ok := h.hgSimUser(w, r)
		if !ok {
			return
		}
		var event hgSimTrackingEvent
		if signed {
			if len(h.simulation.logisticsKey) != 32 {
				hgError(w, r, hgerrors.New(hgerrors.HGPaymentChannelUnavailable))
				return
			}
			raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<10))
			if err != nil {
				hgError(w, r, hgerrors.New(hgerrors.HGCommonInvalidParam))
				return
			}
			if !h.simulation.hgSimVerifyLogistics(raw, r.Header.Get("X-MLC-Logistics-Timestamp"), r.Header.Get("X-MLC-Logistics-Signature"), time.Now()) {
				hgError(w, r, hgerrors.New(hgerrors.HGCommonForbidden))
				return
			}
			if err = json.Unmarshal(raw, &event); err != nil {
				hgError(w, r, hgerrors.New(hgerrors.HGCommonInvalidParam))
				return
			}
		} else if !hgDecodeLimit(w, r, &event, 4<<10) {
			return
		}
		ctx, cancel := hgContext(r)
		defer cancel()
		err := h.simulation.hgSimRecordTracking(ctx, actor, event)
		hgCheckoutResult(w, r, struct {
			EventID string `json:"eventId"` // 已被当前承运商入口持久化的稳定事件标识。
		}{event.ID}, err)
	}
}
