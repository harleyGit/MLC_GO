package hgerrors

const (
	HGPaymentOrderNotFound       Code = 1501001
	HGPaymentOrderExpired        Code = 1501002
	HGPaymentChannelUnavailable  Code = 1501003
	HGPaymentIdempotencyConflict Code = 1503001
	HGPaymentRefundNotAllowed    Code = 1503002
	HGPaymentCallbackInvalid     Code = 1503003
	HGPaymentPINRequired         Code = 1503004
	HGPaymentPINInvalid          Code = 1503005
	HGPaymentPINLocked           Code = 1503006
	HGPaymentChallengeInvalid    Code = 1503007
	HGPaymentBalanceInsufficient Code = 1503008
	HGPaymentCardFrozen          Code = 1503009
)

var hgPayment = []Definition{
	{HGPaymentOrderNotFound, "PAYMENT_ORDER_NOT_FOUND", "支付订单不存在", 404, false},
	{HGPaymentOrderExpired, "PAYMENT_ORDER_EXPIRED", "支付订单已过期", 409, false},
	{HGPaymentChannelUnavailable, "PAYMENT_CHANNEL_UNAVAILABLE", "支付渠道不可用", 503, true},
	{HGPaymentIdempotencyConflict, "PAYMENT_IDEMPOTENCY_CONFLICT", "幂等键对应的请求内容不同", 409, false},
	{HGPaymentRefundNotAllowed, "PAYMENT_REFUND_NOT_ALLOWED", "当前订单不可退款", 409, false},
	{HGPaymentCallbackInvalid, "PAYMENT_CALLBACK_INVALID", "支付回调校验失败", 400, false},
	{HGPaymentPINRequired, "PAYMENT_PIN_REQUIRED", "请先设置独立的模拟支付密码", 409, false},
	{HGPaymentPINInvalid, "PAYMENT_PIN_INVALID", "模拟支付密码错误", 403, false},
	{HGPaymentPINLocked, "PAYMENT_PIN_LOCKED", "尝试次数过多，请稍后再试", 429, true},
	{HGPaymentChallengeInvalid, "PAYMENT_CHALLENGE_INVALID", "支付授权已失效，请重新核对收银台", 409, false},
	{HGPaymentBalanceInsufficient, "PAYMENT_BALANCE_INSUFFICIENT", "模拟银行卡可用余额不足", 409, false},
	{HGPaymentCardFrozen, "PAYMENT_CARD_FROZEN", "模拟银行卡已冻结", 409, false},
}
