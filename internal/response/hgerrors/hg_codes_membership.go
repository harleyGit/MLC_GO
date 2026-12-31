package hgerrors

// HGMembershipModuleID 是平台会员与权益的业务错误号段。
const HGMembershipModuleID = 24

const (
	HGMembershipInvalidArgument        Code = 2400001
	HGMembershipIdempotencyConflict    Code = 2400002
	HGMembershipVersionConflict        Code = 2400003
	HGMembershipTemporarilyUnavailable Code = 2400004
	HGMembershipPermissionDenied       Code = 2400005
	HGMembershipRateLimited            Code = 2400006
	HGMembershipRuleLimit              Code = 2401001
	HGMembershipQuoteExpired           Code = 2402001
	HGMembershipPriceChanged           Code = 2402002
	HGMembershipPurchaseInProgress     Code = 2402003
	HGMembershipUpgradeNotEligible     Code = 2402004
	HGMembershipPlanDisabled           Code = 2402005
	HGMembershipBenefitNotEligible     Code = 2403001
	HGMembershipBenefitExhausted       Code = 2403002
)

// 重复签到和履约处理中均由成功响应携带状态。
var hgMembership = []Definition{
	{HGMembershipInvalidArgument, "MEMBERSHIP_INVALID_ARGUMENT", "会员请求参数无效", 400, false},
	{HGMembershipIdempotencyConflict, "MEMBERSHIP_IDEMPOTENCY_CONFLICT", "幂等键对应的会员请求内容不同", 409, false},
	{HGMembershipVersionConflict, "MEMBERSHIP_VERSION_CONFLICT", "会员状态已变化，请刷新后再操作", 409, false},
	{HGMembershipTemporarilyUnavailable, "MEMBERSHIP_TEMPORARILY_UNAVAILABLE", "会员服务暂时不可用，请稍后再试", 503, true},
	{HGMembershipPermissionDenied, "MEMBERSHIP_PERMISSION_DENIED", "无权执行此会员操作", 403, false},
	{HGMembershipRateLimited, "MEMBERSHIP_RATE_LIMITED", "会员请求过于频繁，请稍后再试", 429, true},
	{HGMembershipRuleLimit, "MEMBERSHIP_RULE_LIMIT", "已达到成长任务奖励上限", 409, false},
	{HGMembershipQuoteExpired, "MEMBERSHIP_QUOTE_EXPIRED", "会员报价已过期，请重新确认", 409, false},
	{HGMembershipPriceChanged, "MEMBERSHIP_PRICE_CHANGED", "会员价格已变化，请核对最新报价", 409, false},
	{HGMembershipPurchaseInProgress, "MEMBERSHIP_PURCHASE_IN_PROGRESS", "已有会员订单正在处理，请查看订单状态", 409, false},
	{HGMembershipUpgradeNotEligible, "MEMBERSHIP_UPGRADE_NOT_ELIGIBLE", "当前会员状态不符合升级条件", 409, false},
	{HGMembershipPlanDisabled, "MEMBERSHIP_PLAN_DISABLED", "该会员套餐已停用，请重新选择", 409, false},
	{HGMembershipBenefitNotEligible, "MEMBERSHIP_BENEFIT_NOT_ELIGIBLE", "当前不符合该会员权益的使用条件", 403, false},
	{HGMembershipBenefitExhausted, "MEMBERSHIP_BENEFIT_EXHAUSTED", "该会员权益已用完", 409, false},
}
