package dto

import "time"

// HGProfile 是 GET /me/profile 的本人等级快照，沿用现有会员 HTTP 字段。
type HGProfile struct {
	Level           uint8   `json:"level"`                    // 依据生效门槛计算的等级，0 至 6。
	Name            string  `json:"level_name"`               // 当前等级展示名称。
	Experience      uint64  `json:"experience,string"`        // 累计整数 EXP，十进制字符串。
	CurrentLevelEXP uint64  `json:"current_level_exp,string"` // 本级门槛，整数 EXP。
	NextLevel       *uint8  `json:"next_level"`               // 下一等级，满级为 null。
	NextLevelEXP    *uint64 `json:"next_level_exp,string"`    // 下一级所需整数 EXP，满级为 null。
	RemainingEXP    uint64  `json:"remaining_exp,string"`     // 距升级剩余整数 EXP，满级为 0。
	ProgressBPS     uint16  `json:"progress_bps"`             // 当前等级区间进度，0 至 10000，满级为 10000。
	Version         uint64  `json:"version,string"`           // 本人快照版本，初始为 0。
	ConfigVersion   uint64  `json:"config_version,string"`    // 等级门槛配置版本。
}

// HGCheckIn 是 POST /me/checkin 的成功载荷，重复签到返回原奖励和最新成长状态。
type HGCheckIn struct {
	Day          string `json:"business_date"`            // 会员时区的 YYYY-MM-DD 业务日期。
	Delta        int64  `json:"earned_exp,string"`        // 当日签到奖励整数 EXP，重复签到沿用首次结果。
	LedgerID     uint64 `json:"ledger_id,string"`         // 签到流水 ID，未产生流水时为 0。
	Version      uint64 `json:"version,string"`           // 最新成长快照版本。
	Replay       bool   `json:"replay"`                   // 当日已签到时为 true。
	StreakDays   uint32 `json:"streak_days"`              // 当前连续签到周期，1 至 7 天。
	StreakDelta  int64  `json:"streak_earned_exp,string"` // 当日周期奖励整数 EXP，未达成为 0。
	StreakLedger uint64 `json:"streak_ledger_id,string"`  // 周期奖励流水 ID，未发放时为 0。
	CheckedIn    bool   `json:"checked_in"`               // 成功签到或重放均为 true。
	Experience   uint64 `json:"experience,string"`        // 本次读取的最新整数 EXP。
	Level        uint8  `json:"level"`                    // 最新等级，0 至 6。
}

// HGTask 是 GET /me/tasks 的本人任务项，每项仅展示当前有效规则和进度。
type HGTask struct {
	RuleCode       string `json:"rule_code"`               // 跨版本稳定的规则编码。
	Name           string `json:"name"`                    // 当前任务展示名称。
	RewardEXP      uint64 `json:"reward_exp,string"`       // 单次或每周期奖励整数 EXP。
	Period         string `json:"period"`                  // DAILY、LIFETIME 或 SOURCE。
	Current        uint32 `json:"current"`                 // 本日或本周期已完成次数。
	Target         uint32 `json:"target"`                  // 当前目标次数或周期天数。
	EarnedEXP      uint64 `json:"earned_today_exp,string"` // 本业务日已发放整数 EXP。
	CompletedToday bool   `json:"completed_today"`         // 当日是否已完成任务。
	Enabled        bool   `json:"enabled"`                 // 当前规则是否允许发放奖励。
}

// HGExperienceItem 是 GET /me/experience/ledgers 的本人流水项。
type HGExperienceItem struct {
	ID           uint64    `json:"ledger_id,string"`              // 兼容旧端的全局流水 ID。
	Seq          *uint64   `json:"seq,string,omitempty"`          // 用户内递增序号，旧流水未编号时省略。
	RuleCode     string    `json:"rule_code"`                     // 发放或冲正对应的规则编码。
	RuleVersion  uint64    `json:"rule_version,string"`           // 原规则版本。
	SourceType   string    `json:"source_type"`                   // 业务来源类别，排除其他用户标识。
	Delta        int64     `json:"delta,string"`                  // 整数 EXP 变化量，冲正时为负。
	BalanceAfter uint64    `json:"balance_after,string"`          // 变更后的累计整数 EXP。
	CreatedAt    time.Time `json:"created_at"`                    // UTC 毫秒时间，按 RFC3339 输出。
	OriginalRef  *uint64   `json:"original_ref,string,omitempty"` // 冲正时引用原流水 ID，普通奖励省略。
}

// HGExperiencePage 是会员流水的游标分页载荷，整体放入现有响应信封。
type HGExperiencePage struct {
	Items      []HGExperienceItem `json:"items"`       // 本人倒序流水，默认 20 条，最多 100 条，空页为 []。
	NextCursor string             `json:"next_cursor"` // 不透明续页游标，末页为空串。
	HasMore    bool               `json:"has_more"`    // 是否存在下一页。
}

// HGPublicProfile 是 POST /profiles/batch 的公开徽章，最多 100 人。
type HGPublicProfile struct {
	UserID         string `json:"user_id"`         // 公开用户标识，原样保留。
	Level          uint8  `json:"level"`           // 可公开的等级，0 至 6。
	MembershipType string `json:"membership_type"` // 可公开的档位，normal、vip 或 svip。
}
