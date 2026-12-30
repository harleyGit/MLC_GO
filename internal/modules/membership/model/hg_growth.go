package model

import "time"

// HGLevel 是一条已发布的成长等级配置。
type HGLevel struct {
	Version    uint64 // 等级配置版本，同一版本有七个有序门槛。
	Level      uint8  // 成长等级，0 至 6。
	Name       string // 当前配置中的展示名称。
	MinimumEXP uint64 // 进入该等级的最少整数 EXP。
}

// HGLevelForExperience 从已校验、按门槛递增的完整等级配置计算当前等级。
func HGLevelForExperience(levels []HGLevel, experience uint64) HGLevel {
	for index := len(levels) - 1; index > 0; index-- {
		if experience >= levels[index].MinimumEXP {
			return levels[index]
		}
	}
	return levels[0]
}

// HGProfile 是用户的权威成长快照，独立于付费身份和钱包。
type HGProfile struct {
	UserID             string // users 表的规范用户标识。
	Experience         uint64 // 当前累计整数 EXP。
	Level              uint8  // 最近一次写入时的等级，0 至 6。
	LevelConfigVersion uint64 // 计算快照等级使用的配置版本。
	Version            uint64 // 有效成长变更版本，0 表示初始快照。
}

// HGRule 是在业务发生时刻生效的成长奖励规则。
type HGRule struct {
	Code          string // 跨版本稳定的规则编码。
	Version       uint64 // 不可变配置版本。
	Name          string // 任务展示名称。
	RewardEXP     uint64 // 每次或每消费单位的整数 EXP。
	SpendStepCent uint64 // 按消费发放的最小人民币分单位，0 表示固定奖励。
	Period        string // DAILY、LIFETIME 或 SOURCE，决定业务键范围。
	MaxDailyCount uint32 // 每日成功奖励次数上限，0 表示不按次数限额。
	MaxDailyEXP   uint64 // 每日奖励 EXP 上限，0 表示不按 EXP 限额。
	Enabled       bool   // 该版本是否允许新增奖励。
}

// HGExperienceEntry 是本人查询的追加式成长流水。
type HGExperienceEntry struct {
	ID           uint64    // 本库流水序号，用于倒序游标。
	RuleCode     string    // 本次使用的稳定规则编码。
	RuleVersion  uint64    // 奖励按此规则版本计算。
	SourceType   string    // 业务来源类型，供展示与对账。
	Delta        int64     // 本次实际变化的整数 EXP。
	BalanceAfter uint64    // 本次变化后累计的整数 EXP。
	LevelBefore  uint8     // 变更前等级，0 至 6。
	LevelAfter   uint8     // 变更后等级，0 至 6。
	OccurredAt   time.Time // 权威业务发生时刻，UTC 毫秒。
	CreatedAt    time.Time // 流水落库时刻，UTC 毫秒。
}
