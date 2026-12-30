package service

import (
	"MLC_GO/internal/response/hgerrors"
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"MLC_GO/internal/modules/membership/model"
	"MLC_GO/internal/modules/trade"
	q "MLC_GO/internal/pkg/mysql/queries"
)

// HGPurchaseCatalog 列出已绑定可售 SKU 的平台套餐。
func (s *HGSubscriptionService) HGPurchaseCatalog(ctx context.Context) ([]model.HGPlan, error) {
	rows, err := s.db.QueryContext(ctx, q.HGMembershipPlanCatalogSQL)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	plans := make([]model.HGPlan, 0, 6)
	for rows.Next() {
		plan, err := hgScanPlan(rows)
		if err != nil {
			return nil, err
		}
		plans = append(plans, plan)
	}
	return plans, rows.Err()
}

// HGTradeBuyer 是现有统一收银台的调用契约，会员域不操作订单表，只通过该接口下单和报价。
type HGTradeBuyer interface {
	HGQuoteSimOrder(ctx context.Context, buyer string, input trade.HGSimQuoteInput) (trade.HGSimQuoteView, error)
	HGCreateSimOrder(ctx context.Context, buyer string, input trade.HGSimCreateInput) (trade.HGSimOrderView, error)
}

// HGPurchaseQuote 通过现有统一收银台生成无地址的报价，价格由平台套餐快照和当前订阅状态决定。
func (s *HGSubscriptionService) HGPurchaseQuote(ctx context.Context, userID, planCode string, buyerPort HGTradeBuyer) (trade.HGSimQuoteView, model.HGPriceQuote, error) {
	if buyerPort == nil {
		return trade.HGSimQuoteView{}, model.HGPriceQuote{}, hgerrors.New(hgerrors.HGPaymentChannelUnavailable)
	}
	plan, err := s.HGPlan(ctx, strings.TrimSpace(planCode))
	if err != nil || !plan.Enabled {
		return trade.HGSimQuoteView{}, model.HGPriceQuote{}, model.HGErrPlanUnavailable
	}
	var skuID, productID string
	var price int64
	var available int64
	var now time.Time
	err = s.db.QueryRowContext(ctx, q.HGMembershipSKUForPlanSQL, plan.Code, plan.Version, plan.PriceCent).
		Scan(&skuID, &productID, &price, &available, &now)
	if errors.Is(err, sql.ErrNoRows) {
		return trade.HGSimQuoteView{}, model.HGPriceQuote{}, model.HGErrPlanUnavailable
	}
	if err != nil {
		return trade.HGSimQuoteView{}, model.HGPriceQuote{}, err
	}
	sub, err := s.HGSubscription(ctx, userID)
	if err != nil {
		return trade.HGSimQuoteView{}, model.HGPriceQuote{}, err
	}
	priced, err := model.HGQuoteMembership(sub, plan, now)
	if err != nil {
		return trade.HGSimQuoteView{}, model.HGPriceQuote{}, err
	}
	quote, err := buyerPort.HGQuoteSimOrder(ctx, userID, trade.HGSimQuoteInput{ProductID: productID, SKUID: skuID, Quantity: 1})
	if err != nil {
		return trade.HGSimQuoteView{}, model.HGPriceQuote{}, err
	}
	if priced.PayCent != quote.Breakdown.Payable || priced.PlanVer != quote.PriceVersion || priced.ListCent != price || available < 1 {
		return trade.HGSimQuoteView{}, model.HGPriceQuote{}, model.HGErrQuoteConflict
	}
	return quote, priced, nil
}

// HGCreateOrder 使用服务端报价创建无地址会员订单，返回统一支付 ID 供原收银台完成付款。
func (s *HGSubscriptionService) HGCreateOrder(ctx context.Context, userID, quoteID, requestID string, buyerPort HGTradeBuyer) (trade.HGSimOrderView, error) {
	quoteID, requestID = strings.TrimSpace(quoteID), strings.TrimSpace(requestID)
	if quoteID == "" || requestID == "" || len(quoteID) > 64 || len(requestID) > 64 || buyerPort == nil {
		return trade.HGSimOrderView{}, model.HGErrPlanUnavailable
	}
	var isCard bool
	if err := s.db.QueryRowContext(ctx, q.HGMembershipPurchaseQuoteSQL, quoteID, userID).Scan(&isCard); err != nil {
		return trade.HGSimOrderView{}, err
	}
	if !isCard {
		return trade.HGSimOrderView{}, model.HGErrQuoteConflict
	}
	return buyerPort.HGCreateSimOrder(ctx, userID, trade.HGSimCreateInput{QuoteID: quoteID, RequestID: requestID})
}

// HGFulfillNow 同步尝试一次虚拟履约；失败返回当前履约状态供后台重试，不推翻已提交的付款。
func (s *HGSubscriptionService) HGFulfillNow(ctx context.Context, orderID string) {
	call, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	_ = s.HGFulfillOrder(call, orderID)
}
