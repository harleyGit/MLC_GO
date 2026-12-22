package HGRouterPackage

import (
	"MLC_GO/internal/modules/commerce"
	config "MLC_GO/internal/pkg/config"
	"MLC_GO/internal/pkg/permission"
	"net/http"
)

// hgCommerceSimulationRoutes 复用 Commerce 的 JWT、API Guard 与签名路径；正常实例不列出或注册模拟接口。
func hgCommerceSimulationRoutes(h *commerce.HGHandler) []RouteSpec {
	var capabilities, activate, card, ledger http.HandlerFunc
	var pin, enrollPIN, resetPIN, challenge http.HandlerFunc
	var quote, create, orders, detail, byRequest, cancel http.HandlerFunc
	var cashier, payment, attempt, confirm http.HandlerFunc
	var receipt, settlements http.HandlerFunc
	var requestSale, sale, reviewSale, merchantSales, opsSale http.HandlerFunc
	if h != nil {
		if !h.HGHasSimTrade() {
			return nil
		}
		capabilities, activate, card, ledger = h.HGSimCapabilities, h.HGSimCardActivate, h.HGSimCardRead, h.HGSimCardLedger
		pin, enrollPIN, resetPIN, challenge = h.HGSimPINRead, h.HGSimPINEnroll, h.HGSimPINReset, h.HGSimIssueChallenge
		quote, create, orders, detail, byRequest, cancel = h.HGSimQuoteOrder, h.HGSimCreateOrder, h.HGSimOrders,
			h.HGSimOrderDetail, h.HGSimOrderRequest, h.HGSimCancelOrder
		cashier, payment, attempt, confirm = h.HGSimCashier, h.HGSimPaymentStatus, h.HGSimPaymentAttempt, h.HGSimConfirmPayment
		receipt, settlements = h.HGSimConfirmReceipt, h.HGSimMerchantSettlements
		requestSale, sale, reviewSale = h.HGSimRequestAfterSale, h.HGSimReadAfterSale, h.HGSimReviewAfterSale
		merchantSales, opsSale = h.HGSimMerchantAfterSales, h.HGSimOpsAfterSale
	} else {
		cfg, err := config.HGLoadTradeSimulationConfig()
		if err != nil || !cfg.Isolated() {
			return nil
		}
	}
	routes := []RouteSpec{
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/simulation/capabilities", true, "隔离模拟交易服务能力", capabilities),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/simulation/bank/card/activate", true, "幂等激活本人虚拟银行卡", activate),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/simulation/bank/card", true, "读取本人模拟卡及余额", card),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/simulation/bank/card/entries", true, "按游标读取本人模拟卡分录", ledger),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/simulation/bank/pin", true, "读取本人模拟 PIN 设置状态", pin),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/simulation/bank/pin/enroll", true, "强验证后设置模拟 PIN", enrollPIN),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/simulation/bank/pin/reset", true, "强验证后重置模拟 PIN", resetPIN),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/simulation/payments/challenges", true, "本人模拟支付单次交易授权", challenge),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/simulation/quotes", true, "报价并核对本人地址", quote),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/simulation/orders", true, "消费一次性报价并预占库存", create),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/simulation/orders", true, "本人模拟订单列表", orders),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/simulation/orders/detail", true, "本人模拟订单及收货快照", detail),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/simulation/order-requests", true, "查询本人建单请求结果", byRequest),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/simulation/orders/cancel", true, "关闭本人未支付模拟订单", cancel),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/simulation/payments/cashier", true, "本人虚拟卡收银台", cashier),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/simulation/payments/detail", true, "本人权威支付状态", payment),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/simulation/payments/attempts", true, "本人原尝试结果", attempt),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/simulation/payments/confirm", true, "消费本人挑战并原子确认付款", confirm),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/simulation/orders/confirm-receipt", true, "确认本人已由可信物流签收的模拟订单", receipt),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/simulation/merchant/settlements", true, "本店模拟结算流水", settlements, permission.HGMallOrderRead),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/simulation/orders/after-sales", true, "本人模拟订单申请售后", requestSale),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/simulation/orders/after-sales/detail", true, "本人模拟订单售后详情", sale),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/simulation/merchant/after-sales", true, "本店模拟售后列表", merchantSales, permission.HGMallOrderRead),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/simulation/merchant/after-sales/review", true, "核验本店模拟售后和退货", reviewSale, permission.HGSimTradeAfterSaleReview),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/simulation/ops/after-sales/detail", true, "核对模拟售后工单", opsSale, permission.HGSimTradeOpsRead),
	}
	return append(routes, hgSimFulfillmentRoutes(h)...)
}

func hgSimFulfillmentRoutes(h *commerce.HGHandler) []RouteSpec {
	var orders, detail, point, receiver, pack, pickup, cancel, waybill http.HandlerFunc
	var buyerTracking, merchantTracking, opsTracking, reportTracking, callback http.HandlerFunc
	if h != nil {
		orders, detail, point, receiver = h.HGSimMerchantOrders, h.HGSimMerchantOrderDetail, h.HGSimPickupPoint, h.HGSimMerchantReceiver
		pack, pickup = h.HGSimFulfillmentAction("pack"), h.HGSimFulfillmentAction("pickup")
		cancel, waybill = h.HGSimFulfillmentAction("cancel"), h.HGSimFulfillmentAction("waybill")
		buyerTracking, merchantTracking, opsTracking = h.HGSimLogisticsHandler("buyer"), h.HGSimLogisticsHandler("merchant"), h.HGSimLogisticsHandler("carrier")
		reportTracking, callback = h.HGSimTrackingHandler(false), h.HGSimTrackingHandler(true)
	}
	return []RouteSpec{
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/simulation/merchant/orders", true, "本店已付模拟订单列表", orders, permission.HGMallOrderRead),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/simulation/merchant/orders/detail", true, "本店已付模拟订单详情", detail, permission.HGMallOrderRead),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/simulation/merchant/pickup-point", true, "查询本店模拟取件点", point, permission.HGMallOrderRead),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/simulation/merchant/pickup-point", true, "维护本店模拟取件点", point, permission.HGMallOrderShip),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/simulation/merchant/fulfillment/receiver", true, "审计解封本店未揽收订单收货信息", receiver, permission.HGMallOrderShip),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/simulation/merchant/fulfillment/pack", true, "确认本店模拟订单打包", pack, permission.HGMallOrderShip),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/simulation/merchant/fulfillment/pickups", true, "受理本店模拟快递预约", pickup, permission.HGMallOrderShip),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/simulation/merchant/fulfillment/pickups/cancel", true, "撤销本店未揽收模拟运单", cancel, permission.HGMallOrderShip),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/simulation/merchant/fulfillment/waybills", true, "手工登记本店模拟运单待揽收", waybill, permission.HGMallOrderShip),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/simulation/orders/logistics", true, "本人模拟订单可信物流", buyerTracking),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/simulation/merchant/orders/logistics", true, "本店模拟订单可信物流", merchantTracking, permission.HGMallOrderRead),
		NewRouteSpec("commerce", http.MethodGet, HGCommerceBasePath, "/simulation/ops/logistics", true, "授权模拟承运商查验运单", opsTracking, permission.HGSimTradeCarrierWrite),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/simulation/ops/logistics/events", true, "授权模拟身份登记物流轨迹", reportTracking, permission.HGSimTradeCarrierWrite),
		NewRouteSpec("commerce", http.MethodPost, HGCommerceBasePath, "/simulation/integrations/logistics/events", true, "独立签名的模拟渠道物流回调", callback, permission.HGSimTradeCarrierWrite),
	}
}
