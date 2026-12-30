package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"MLC_GO/internal/modules/membership/model"
	"MLC_GO/internal/modules/membership/service"
	response "MLC_GO/internal/response"
	"MLC_GO/internal/response/hgerrors"
)

var hgPurchaseID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// HGWithSubscription 在启动时注入订阅查询和统一收银台。普通 debug 只开放查询。
func (h *HGHandler) HGWithSubscription(svc *service.HGSubscriptionService, buyer service.HGTradeBuyer) *HGHandler {
	h.subscription, h.buyer = svc, buyer
	return h
}

// HGSubscriptionRoutes 统一限制订阅请求的身份、执行时间与错误响应。
func (h *HGHandler) HGSubscriptionRoutes(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := hgMembershipUser(w, r)
		if !ok {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		data, err := h.hgSubscriptionRequest(ctx, w, r, user, action)
		if err != nil {
			switch {
			case errors.Is(err, model.HGErrQuoteConflict), errors.Is(err, model.HGErrSVIPActiveBuyVIP), errors.Is(err, model.HGErrPlanUnavailable), errors.Is(err, model.HGErrUpgradePendingPolicy):
				err = hgerrors.Wrap(hgerrors.HGCommonConflict, err)
			}
			def := hgerrors.Resolve(err)
			if def.HTTPStatus == 400 {
				hgMembershipInvalid(w, r)
				return
			}
			if def.HTTPStatus == 500 {
				hgMembershipError(w, r, err)
				return
			}
			response.HGFailError(w, r, def.HTTPStatus, response.HGErrorResult{Code: response.InvalidParam.Code, Message: def.Message}, err)
			return
		}
		response.SuccessResult(w, r, data)
	}
}

type hgPlanView struct {
	Code      string `json:"plan_code"`         // 平台套餐稳定编码。
	Type      string `json:"type"`              // vip 或 svip。
	Days      int64  `json:"duration_days"`     // 有效期天数。
	Price     int64  `json:"price_cent,string"` // 标准价格，整数分。
	Version   uint64 `json:"version,string"`    // 套餐版本。
	Available bool   `json:"available"`         // 是否已绑定可售 SKU 且收银台已装配。
}

type hgRecordView struct {
	ID        uint64    `json:"ledger_id,string"`   // 本人流水序号。
	OrderID   string    `json:"order_id"`           // 原订单标识。
	Change    string    `json:"change_type"`        // 开通、续期、升级或撤销。
	Type      string    `json:"type"`               // 原会员档位。
	Days      int64     `json:"duration_days"`      // 增减天数。
	Amount    int64     `json:"amount_cent,string"` // 实付或冲正整数分。
	ExpireAt  time.Time `json:"expire_at"`          // 变更后到期时间。
	CreatedAt time.Time `json:"created_at"`         // 记录的 UTC 时间。
}

func (h *HGHandler) hgSubscriptionRequest(ctx context.Context, w http.ResponseWriter, r *http.Request, user, action string) (any, error) {
	if h.subscription == nil {
		return nil, hgerrors.New(hgerrors.HGCommonUnavailable)
	}
	svc := h.subscription
	cursor := r.URL.Query().Get("cursor")
	switch action {
	case "plans":
		plans, err := svc.HGPlans(ctx)
		if err != nil {
			return nil, err
		}
		catalog, err := svc.HGPurchaseCatalog(ctx)
		if err != nil {
			return nil, err
		}
		available := make(map[string]bool, len(catalog))
		for _, p := range catalog {
			available[p.Code] = true
		}
		views := make([]hgPlanView, 0, len(plans))
		for _, p := range plans {
			views = append(views, hgPlanView{p.Code, p.Type, p.DurationDay, p.PriceCent, p.Version, h.buyer != nil && available[p.Code]})
		}
		return views, nil
	case "subscription":
		sub, now, err := svc.HGCurrentSubscription(ctx, user)
		if err != nil {
			return nil, err
		}
		typ := sub.HGEffectiveType(now)
		status := sub.Status
		if typ == model.MembershipNormal && status == "active" {
			status = "expired"
		}
		var expiry *time.Time
		if sub.Version > 0 {
			expiry = &sub.ExpireAt
		}
		return map[string]any{"type": typ, "status": status, "expire_at": expiry, "version": strconv.FormatUint(sub.Version, 10)}, nil
	case "records":
		var before uint64
		if cursor != "" {
			var valid bool
			before, valid = hgDecodeCursor(cursor)
			if !valid {
				return nil, hgerrors.New(hgerrors.HGCommonInvalidParam)
			}
		}
		records, next, err := svc.HGRecordsPage(ctx, user, before)
		if err != nil {
			return nil, err
		}
		items := make([]hgRecordView, 0, len(records))
		for _, rec := range records {
			items = append(items, hgRecordView{rec.ID, rec.OrderID, rec.ChangeType, rec.Type, rec.Days, rec.AmountCent, rec.ExpireAt, rec.CreatedAt})
		}
		var token string
		if next != 0 {
			token = hgEncodeCursor(next)
		}
		return map[string]any{"items": items, "next_cursor": token, "has_more": next != 0}, nil
	case "orders":
		if cursor != "" && !hgPurchaseID.MatchString(cursor) {
			return nil, hgerrors.New(hgerrors.HGCommonInvalidParam)
		}
		items, next, err := svc.HGOrdersPage(ctx, user, cursor)
		return map[string]any{"items": items, "next_cursor": next, "has_more": next != ""}, err
	}
	if h.buyer == nil {
		return nil, hgerrors.New(hgerrors.HGPaymentChannelUnavailable)
	}
	var input struct {
		Plan    string `json:"plan_code"`  // 仅报价使用。
		Quote   string `json:"quote_id"`   // 仅下单使用，绑定本人。
		Request string `json:"request_id"` // 下单重试沿用原请求标识。
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF {
		return nil, hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	if action == "quote" && hgPurchaseID.MatchString(input.Plan) && input.Quote == "" && input.Request == "" {
		quote, price, err := svc.HGPurchaseQuote(ctx, user, input.Plan, h.buyer)
		if err != nil {
			return nil, err
		}
		return map[string]any{"quote_id": quote.ID, "plan_code": price.PlanCode, "quote_kind": price.Kind, "duration_days": price.Days, "breakdown": quote.Breakdown, "expires_at": quote.ExpiresAt}, nil
	}
	if action == "create" && input.Plan == "" && hgPurchaseID.MatchString(input.Quote) && hgPurchaseID.MatchString(input.Request) {
		return svc.HGCreateOrder(ctx, user, input.Quote, input.Request, h.buyer)
	}
	return nil, hgerrors.New(hgerrors.HGCommonInvalidParam)
}
