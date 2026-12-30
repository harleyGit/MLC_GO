package model

// HGRewardResult 是已提交的成长奖励结果。重复请求返回第一次对应的变更。
type HGRewardResult struct {
	Profile  HGProfile // 本次事务内读到的用户快照，可能包含首笔奖励后的其他变更。
	LedgerID uint64    // 业务流水序号，未应用规则时为 0。
	Delta    int64     // 此业务首次实际奖励的整数 EXP，重复请求与首次一致。
	Day      string    // 奖励按会员业务时区归属的 YYYY-MM-DD。
	Replay   bool      // 已有事件或业务键，本次未再次发放。
}

const HGCheckInRule = "daily_checkin" // 本人签到唯一允许由 HTTP 入口触发的成长规则。
