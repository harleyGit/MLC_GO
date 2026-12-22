package hgerrors

const (
	HGMallProductNotFound         Code = 1401001
	HGMallProductOffShelf         Code = 1401002
	HGMallSKUNotFound             Code = 1401003
	HGMallCategoryTemplateChanged Code = 1401004
	HGMallCategoryTemplateInvalid Code = 1401005
	HGMallAttributeRequired       Code = 1401006
	HGMallAttributeInvalid        Code = 1401007
	HGMallCategoryNotAllowed      Code = 1401008
	HGMallSKUCombinationDuplicate Code = 1401009
	HGMallSKULimitExceeded        Code = 1401010
	HGMallMembershipPlanInvalid   Code = 1401011
	HGMallAttributeSKUInUse       Code = 1401012
	HGMallStockLockFailed         Code = 1402001
	HGMallStockReservationExpired Code = 1402002
	HGMallPurchaseLimitExceeded   Code = 1402003
	HGMallStockInsufficient       Code = 1402004
	HGMallPurchaseUnavailable     Code = 1402005
	HGMallOrderNotFound           Code = 1403001
	HGMallOrderStatusConflict     Code = 1403002
	HGMallOrderAlreadyPaid        Code = 1403003
	HGMallOrderExpired            Code = 1403004
	HGMallQuoteExpired            Code = 1403005
	HGMallQuoteChanged            Code = 1403006
	HGMallOrderNotDelivered       Code = 1403007
	HGMallAfterSaleBlocked        Code = 1403008
	HGMallCouponInvalid           Code = 1404001
	HGMallCouponExpired           Code = 1404002
	HGMallAddressRequired         Code = 1404003
	HGMallGroupBuyFull            Code = 1405001
	HGMallGroupBuyExpired         Code = 1405002
)

var hgMall = []Definition{
	{HGMallProductNotFound, "MALL_PRODUCT_NOT_FOUND", "商品不存在", 404, false},
	{HGMallProductOffShelf, "MALL_PRODUCT_OFF_SHELF", "商品已下架", 409, false},
	{HGMallSKUNotFound, "MALL_SKU_NOT_FOUND", "SKU 不存在", 404, false},
	{HGMallCategoryTemplateChanged, "MALL_CATEGORY_TEMPLATE_CHANGED", "类目模板已更新，请重新加载后核对商品属性", 409, false},
	{HGMallCategoryTemplateInvalid, "MALL_CATEGORY_TEMPLATE_INVALID", "类目模板或商品类型无效", 400, false},
	{HGMallAttributeRequired, "MALL_ATTRIBUTE_REQUIRED", "请填写必填属性并选择必填销售规格", 400, false},
	{HGMallAttributeInvalid, "MALL_ATTRIBUTE_VALUE_INVALID", "属性或销售规格不符合类目模板", 400, false},
	{HGMallCategoryNotAllowed, "MALL_CATEGORY_NOT_ALLOWED", "请选择当前店铺可经营的叶子类目", 403, false},
	{HGMallSKUCombinationDuplicate, "MALL_SKU_COMBINATION_DUPLICATE", "SKU 规格组合重复", 409, false},
	{HGMallSKULimitExceeded, "MALL_SKU_LIMIT_EXCEEDED", "商品最多支持 5 个销售规格维度、500 个 SKU", 400, false},
	{HGMallMembershipPlanInvalid, "MALL_MEMBERSHIP_PLAN_INVALID", "请选择本店有效的会员权益方案及版本", 400, false},
	{HGMallAttributeSKUInUse, "MALL_ATTRIBUTE_SKU_IN_USE", "当前类目模板仍将该属性用作销售规格，请先更新引用模板", 409, false},
	{HGMallStockLockFailed, "MALL_STOCK_LOCK_FAILED", "库存锁定失败", 503, true},
	{HGMallStockReservationExpired, "MALL_STOCK_RESERVATION_EXPIRED", "库存预占已失效", 409, false},
	{HGMallPurchaseLimitExceeded, "MALL_PURCHASE_LIMIT_EXCEEDED", "超过限购数量", 409, false},
	{HGMallStockInsufficient, "MALL_STOCK_INSUFFICIENT", "商品库存不足", 409, false},
	{HGMallPurchaseUnavailable, "MALL_PURCHASE_UNAVAILABLE", "商品当前不可购买", 409, false},
	{HGMallOrderNotFound, "MALL_ORDER_NOT_FOUND", "订单不存在", 404, false},
	{HGMallOrderStatusConflict, "MALL_ORDER_STATUS_CONFLICT", "订单状态不允许操作", 409, false},
	{HGMallOrderAlreadyPaid, "MALL_ORDER_ALREADY_PAID", "订单已支付", 409, false},
	{HGMallOrderExpired, "MALL_ORDER_EXPIRED", "订单已超时", 409, false},
	{HGMallQuoteExpired, "MALL_QUOTE_EXPIRED", "报价已过期，请重新确认订单", 409, false},
	{HGMallQuoteChanged, "MALL_QUOTE_CHANGED", "商品价格或地址已变化，请核对最新报价", 409, false},
	{HGMallOrderNotDelivered, "MALL_ORDER_NOT_DELIVERED", "订单尚未可信签收", 409, false},
	{HGMallAfterSaleBlocked, "MALL_AFTER_SALE_BLOCKED", "售后处理期间暂不可执行此操作", 409, false},
	{HGMallCouponInvalid, "MALL_COUPON_INVALID", "优惠券无效", 400, false},
	{HGMallCouponExpired, "MALL_COUPON_EXPIRED", "优惠券已过期", 409, false},
	{HGMallAddressRequired, "MALL_ADDRESS_REQUIRED", "未选择收货地址", 400, false},
	{HGMallGroupBuyFull, "MALL_GROUP_BUY_FULL", "拼单人数已满", 409, false},
	{HGMallGroupBuyExpired, "MALL_GROUP_BUY_EXPIRED", "拼单已结束", 409, false},
}
