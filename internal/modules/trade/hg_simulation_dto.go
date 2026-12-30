package trade

import (
	"encoding/json"
	"time"
)

// HGSimQuoteInput 是模拟实物交易的报价请求，买家身份与金额由服务端确定。
type HGSimQuoteInput struct {
	ProductID string `json:"productId"` // 已公开上架的人民币商品 ID。
	SKUID     string `json:"skuId"`     // 当前公开版本中的可售 SKU ID。
	AddressID string `json:"addressId"` // 个人地址簿业务 ID；查询同时绑定当前买家。
	Quantity  uint32 `json:"quantity"`  // 购买件数，1–10。
}

// HGSimCreateInput 是模拟实物建单请求，同一 quote 只能成功创建一个订单。
type HGSimCreateInput struct {
	QuoteID   string `json:"quoteId"`          // 服务端生成的本人未过期报价 ID。
	RequestID string `json:"requestId"`        // 本人建单的稳定请求标识，网络超时保持不变。
	Remark    string `json:"remark,omitempty"` // 可选配送备注，有界纯文本，仅授权详情可见。
}

// HGSimBreakdown 是报价的整数分拆解；JSON 用十进制字符串保留前端精确度。
type HGSimBreakdown struct {
	Unit     int64 `json:"unitPriceMinor,string"` // 单件模拟人民币分。
	Subtotal int64 `json:"subtotalMinor,string"`  // 单价 × 件数，模拟人民币分。
	Shipping int64 `json:"shippingMinor,string"`  // 运费，模拟人民币分，首期普通配送为零。
	Discount int64 `json:"discountMinor,string"`  // 已验证并冻结的优惠，模拟人民币分。
	Payable  int64 `json:"amountMinor,string"`    // 应付模拟人民币分，创建后不可改写。
}

// HGSimQuoteView 是面向本人可消费一次的服务端报价，不预占库存。
type HGSimQuoteView struct {
	HGSimQuoteInput                 // 已校验的 SKU、数量和地址 ID。
	ID              string          `json:"quoteId"`             // 服务器生成的报价业务 ID。
	ShopID          string          `json:"shopId"`              // 权威店铺 ID。
	Title           string          `json:"title"`               // 已发布商品标题快照。
	Specs           json.RawMessage `json:"specs"`               // 已发布规格快照，空规格用空对象。
	PriceVersion    uint64          `json:"priceVersion,string"` // 即时报价版本，旧价格来源用版本零。
	Breakdown       HGSimBreakdown  `json:"breakdown"`           // 权威分项价格。
	Currency        string          `json:"currency"`            // 固定 CNY，必须同时按 simulation 标识展示。
	ExpiresAt       time.Time       `json:"expiresAt"`           // 权威时钟下报价过期时间。
	ServerNow       time.Time       `json:"serverNow"`           // 同次查询的服务器 UTC 时间。
	Simulation      bool            `json:"simulation"`          // 该接口只返回隔离模拟数据。
}

// HGSimOrderView 用于买家和授权商家查询；不同渠道独立过滤，不传可写状态。
type HGSimOrderView struct {
	OrderID           string          `json:"orderId"`                  // 复用统一交易业务 ID。
	MembershipCard    bool            `json:"membershipCard,omitempty"` // 平台虚拟会员卡，免物流，单独查询开通状态。
	PaymentID         string          `json:"paymentId,omitempty"`      // 本人可见的虚拟卡支付业务 ID。
	ShopID            string          `json:"shopId"`                   // 已验证店铺 ID。
	ProductID         string          `json:"productId"`                // 商品 ID 快照。
	SKUID             string          `json:"skuId"`                    // 选中的规格业务 ID。
	Title             string          `json:"title"`                    // 商品标题快照。
	Specs             json.RawMessage `json:"specs"`                    // 下单冻结的规格。
	Quantity          uint32          `json:"quantity"`                 // 成交数量，1–10 件。
	RemainingQuantity uint32          `json:"remainingQuantity"`        // 扣除已回补件数后的净成交数量，原成交快照仍保留。
	AmountMinor       int64           `json:"amountMinor,string"`       // 应付模拟人民币分，支付和对账以服务端为准。
	RefundedMinor     int64           `json:"refundedMinor,string"`     // 已成功原路退回的模拟人民币分。
	Currency          string          `json:"currency"`                 // 固定 CNY。
	Status            HGTradeState    `json:"status"`                   // 订单主状态。
	PaymentStatus     HGTradeState    `json:"paymentStatus"`            // 支付唯一终态，退款不改已支付事实。
	FulfillmentStatus HGTradeState    `json:"fulfillmentStatus"`        // 履约状态；未付为空。
	AfterSaleStatus   HGTradeState    `json:"afterSaleStatus"`          // 当前或最近售后状态；无售后为空。
	AfterSaleID       string          `json:"afterSaleId,omitempty"`    // 当前或最近售后业务 ID；无售后时省略。
	SettlementStatus  HGTradeState    `json:"settlementStatus"`         // 结算状态，与签收和交易完成区分。
	CloseReason       string          `json:"closeReason,omitempty"`    // 关闭原因；非终止订单不返回。
	Version           uint64          `json:"version,string"`           // 权威版本，前端事件比较和命令 CAS 使用。
	CreatedAt         time.Time       `json:"createdAt"`                // 下单时间，UTC。
	PayDeadline       time.Time       `json:"payDeadline"`              // 数据库支付截止时间，UTC。
	ServerNow         time.Time       `json:"serverNow"`                // 权威查询时钟，前端倒计时使用。
	AllowedActions    []string        `json:"allowedActions"`           // 服务端根据归属与状态计算；空时返回空列表。
	Simulation        bool            `json:"simulation"`               // 模拟资金隔离标识。
}
