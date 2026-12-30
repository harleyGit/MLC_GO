package model

// HGRewardResult 是已提交的成长奖励结果。重复请求返回第一次对应的变更。
type HGRewardResult struct {
	Profile      HGProfile // 本次事务内读到的用户快照，包含本次签到及同周期连续奖励后的变更。
	LedgerID     uint64    // 业务流水序号，未应用规则时为 0。
	Delta        int64     // 每日签到本次实际奖励的整数 EXP，重复请求与首次一致。
	StreakDays   uint32    // 本次签到后当前连续周期天数，范围 1 至 7；非签到奖励为 0。
	StreakDelta  int64     // 该签到业务日周期奖励的整数 EXP；同日重放返回首次原值，客户端须用 Replay 防重复提示。
	StreakLedger uint64    // 该业务日周期奖励的权威流水序号，无周期奖励时为 0；重放仍返回原流水供追溯。
	Day          string    // 奖励按会员业务时区归属的 YYYY-MM-DD。
	Replay       bool      // 当日签到已完成，本次仅补读已提交事实。
}

// HGCheckInRule 是本人签到唯一允许由 HTTP 入口触发的成长规则。
// HGStreakCheckInRule 是连续签到七天奖励规则编码。
// HGStreakCycleDays 是每个连续签到奖励周期要求的有效签到日数。
const (
	HGCheckInRule       = "daily_checkin"
	HGStreakCheckInRule = "continuous_checkin"
	HGStreakCycleDays   = 7
)

// HGTaskProgress 是本人任务的当前进度。只在来源已接入且完成口径明确时返回任务。
type HGTaskProgress struct {
	RuleCode       string // 稳定成长规则编码。
	Name           string // 当前生效规则中的展示名称。
	RewardEXP      uint64 // 当前生效规则单次或单位奖励 EXP。
	Period         string // 规则周期类型，DAILY 或 SOURCE。
	Current        uint32 // 当日或当前周期的已完成数量。
	Target         uint32 // 达成当前阶段的目标数量。
	EarnedEXP      uint64 // 当前业务日该规则在计数器中的已发放 EXP（含今日已达成的周期奖励）。
	CompletedToday bool   // 当前业务日该任务是否已完成。
	Enabled        bool   // 当前生效规则版本是否允许继续发放。
}
