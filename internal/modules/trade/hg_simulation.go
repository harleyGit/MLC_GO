package trade

import (
	"math"
	"slices"

	"MLC_GO/internal/response/hgerrors"
)

const (
	HGSimCheckoutMode   = 2                  // commerce_order 专用模式，旧 debug 为 0、正式为 1。
	HGSimPaymentType    = "VIRTUAL_CARD"     // payment_order 中区别于 SIMULATED、HOSTED 和 COIN。
	HGSimPaymentChannel = "MLC_VIRTUAL_BANK" // 隔离模拟账本产生的本平台付款事实。
	HGSimCurrency       = "CNY"              // 模拟人民币，金额最小单位为分，不可兑换。
	HGSimMaxQuantity    = 10                 // 单实物 SKU 每单上限，沿用商城库存约束。
)

// HGTradeState 是 API 和持久化扩展记录中的稳定状态名；状态机决定每个名字适用的业务范围。
type HGTradeState string

const (
	HGSimCreated         HGTradeState = "CREATED"
	HGSimPendingPayment  HGTradeState = "PENDING_PAYMENT"
	HGSimReady           HGTradeState = "READY"
	HGSimPaid            HGTradeState = "PAID"
	HGSimClosed          HGTradeState = "CLOSED"
	HGSimShipping        HGTradeState = "SHIPPING"
	HGSimDelivered       HGTradeState = "DELIVERED"
	HGSimCompleted       HGTradeState = "COMPLETED"
	HGSimHeld            HGTradeState = "HELD"
	HGSimCommitted       HGTradeState = "COMMITTED"
	HGSimReleased        HGTradeState = "RELEASED"
	HGSimReturned        HGTradeState = "RETURNED"
	HGSimWaitPack        HGTradeState = "WAIT_PACK"
	HGSimPacked          HGTradeState = "PACKED"
	HGSimPickupRequested HGTradeState = "PICKUP_REQUESTED"
	HGSimWaitPickup      HGTradeState = "WAIT_PICKUP"
	HGSimPickupFailed    HGTradeState = "PICKUP_FAILED"
	HGSimCarrierAccepted HGTradeState = "CARRIER_ACCEPTED"
	HGSimInTransit       HGTradeState = "IN_TRANSIT"
	HGSimOutForDelivery  HGTradeState = "OUT_FOR_DELIVERY"
	HGSimRequested       HGTradeState = "REQUESTED"
	HGSimReviewing       HGTradeState = "REVIEWING"
	HGSimApproved        HGTradeState = "APPROVED"
	HGSimWaitReturn      HGTradeState = "WAIT_RETURN"
	HGSimReturnReceived  HGTradeState = "RETURN_RECEIVED"
	HGSimRejected        HGTradeState = "REJECTED"
	HGSimRefundPending   HGTradeState = "REFUND_PENDING"
	HGSimRefunded        HGTradeState = "REFUNDED"
	HGSimFailedRetryable HGTradeState = "FAILED_RETRYABLE"
	HGSimNotEligible     HGTradeState = "NOT_ELIGIBLE"
	HGSimEligible        HGTradeState = "ELIGIBLE"
	HGSimSettling        HGTradeState = "SETTLING"
	HGSimSettled         HGTradeState = "SETTLED"
)

// HGTradeMachine 指定命令认可的状态机；各领域的状态变更须分别持久化或从权威事实推导。
type HGTradeMachine uint8

const (
	HGSimOrders HGTradeMachine = iota + 1
	HGSimPayments
	HGSimReservations
	HGSimFulfillments
	HGSimShipments
	HGSimAfterSales
	HGSimSettlements
)

// 同态请求由服务读取原结果；允许的边只描述首次成功时的变更。
var hgSimTransitions = map[HGTradeMachine]map[HGTradeState][]HGTradeState{
	HGSimOrders: {
		HGSimCreated:        {HGSimPendingPayment, HGSimClosed},
		HGSimPendingPayment: {HGSimPaid, HGSimClosed},
		HGSimPaid:           {HGSimShipping, HGSimRefunded},
		HGSimShipping:       {HGSimDelivered, HGSimRefunded},
		HGSimDelivered:      {HGSimCompleted, HGSimRefunded},
	},
	HGSimPayments: {
		HGSimCreated: {HGSimReady, HGSimClosed},
		HGSimReady:   {HGSimPaid, HGSimClosed},
	},
	HGSimReservations: {
		HGSimHeld:      {HGSimCommitted, HGSimReleased},
		HGSimCommitted: {HGSimReturned},
	},
	HGSimFulfillments: {
		HGSimWaitPack:        {HGSimPacked},
		HGSimPacked:          {HGSimPickupRequested, HGSimWaitPickup},
		HGSimPickupRequested: {HGSimWaitPickup, HGSimPickupFailed, HGSimPacked},
		HGSimWaitPickup:      {HGSimShipping, HGSimPacked},
		HGSimPickupFailed:    {HGSimPickupRequested, HGSimPacked},
		HGSimShipping:        {HGSimDelivered},
	},
	HGSimShipments: {
		HGSimCreated:         {HGSimCarrierAccepted},
		HGSimCarrierAccepted: {HGSimInTransit, HGSimOutForDelivery, HGSimDelivered},
		HGSimInTransit:       {HGSimOutForDelivery, HGSimDelivered},
		HGSimOutForDelivery:  {HGSimDelivered},
	},
	HGSimAfterSales: {
		HGSimRequested:       {HGSimReviewing},
		HGSimReviewing:       {HGSimApproved, HGSimRejected},
		HGSimApproved:        {HGSimRefundPending, HGSimWaitReturn},
		HGSimWaitReturn:      {HGSimReturnReceived},
		HGSimReturnReceived:  {HGSimRefundPending},
		HGSimRefundPending:   {HGSimRefunded, HGSimFailedRetryable},
		HGSimFailedRetryable: {HGSimRefundPending},
	},
	HGSimSettlements: {
		HGSimNotEligible: {HGSimEligible},
		HGSimEligible:    {HGSimSettling},
		HGSimSettling:    {HGSimSettled, HGSimEligible},
	},
}

// HGSimCanTransition 检查指定状态机的单步转换；调用方还须在事务内验证归属、版本和跨领域条件。
func HGSimCanTransition(machine HGTradeMachine, from, to HGTradeState) bool {
	return slices.Contains(hgSimTransitions[machine][from], to)
}

// HGSimRequireOwner 指定买家的精确业务 ID 必须是可信会话主体；其他买家与未找到返回同一错误。
func HGSimRequireOwner(actor, owner string) error {
	if actor == "" || actor != owner {
		return hgerrors.New(hgerrors.HGMallOrderNotFound)
	}
	return nil
}

// HGSimMayConfirmReceipt 是买家与自动任务共用的门禁；shipment 须来自当前有效运单的可信轨迹。
func HGSimMayConfirmReceipt(order, shipment HGTradeState, afterSaleBlocked bool) bool {
	return order == HGSimDelivered && shipment == HGSimDelivered && !afterSaleBlocked
}

// HGSimAmount 以整分计算模拟人民币应付，拒绝非人民币、越界、负数、溢出和零应付。
func HGSimAmount(currency string, unit int64, quantity uint32, shipping, discount int64) (HGSimBreakdown, error) {
	if currency != HGSimCurrency || quantity < 1 || quantity > HGSimMaxQuantity ||
		unit <= 0 || shipping < 0 || discount < 0 || unit > (math.MaxInt64-shipping)/int64(quantity) {
		return HGSimBreakdown{}, hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	subtotal := unit * int64(quantity)
	if discount >= subtotal+shipping {
		return HGSimBreakdown{}, hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	return HGSimBreakdown{
		Unit: unit, Subtotal: subtotal, Shipping: shipping, Discount: discount, Payable: subtotal + shipping - discount,
	}, nil
}
