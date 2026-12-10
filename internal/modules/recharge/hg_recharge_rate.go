package recharge

const (
	hgRechargeFenPerYuan uint64 = 100              // 人民币分与元的换算系数，不改变接口金额单位。
	hgRechargeMaxSafeFen uint64 = 9007199254740991 // JSON number 可精确表示的最大金额，单位分。
)

// HGCNYRechargeBaseCoins 按新充值规则将正整数元换算为基础 M 币：1 元 = 1 币。
// 入参为人民币分，小数元或超限不取整；赠币、已建订单和商城抵扣不使用本函数。
func HGCNYRechargeBaseCoins(hgPayFen uint64) (uint64, bool) {
	if hgPayFen == 0 || hgPayFen > hgRechargeMaxSafeFen || hgPayFen%hgRechargeFenPerYuan != 0 {
		return 0, false
	}
	return hgPayFen / hgRechargeFenPerYuan, true
}
