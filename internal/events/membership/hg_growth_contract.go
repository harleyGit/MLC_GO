package membership

import "MLC_GO/internal/events"

// HGGrowthLedgerChanged 是 EventEnvelope v1 的 membership.experience.changed 草案。
// 复用原载荷和路由名，为已经编号的新流水追加用户内序号。旧消息仍按原载荷读取。
type HGGrowthLedgerChanged struct {
	HGGrowthChanged        // 原成长变更字段及事件元数据，按 userId 分区。
	LedgerSeq       uint64 `json:"ledgerSeq,string"` // 本次提交的用户内流水序号，从 1 开始。
}

const (
	HGLevelUpgradedEvent   = "membership.level.upgraded"
	HGLevelDowngradedEvent = "membership.level.downgraded"
	HGLevelRecomputedEvent = "membership.level.recomputed"
)

// HGLevelChanged 是 EventEnvelope v1 等级变化草案。一次跨越多级只记录起止等级，
// 纯配置重算使用独立事件名，允许无 EXP 流水。
type HGLevelChanged struct {
	events.EventMeta        // 信封版本、来源及追踪信息。
	Change           string `json:"-"`                         // 由事件信封承载的升级、降级或重算事件名。
	UserID           string `json:"userId"`                    // 权威用户 ID 与 Kafka 分区键。
	OldLevel         uint8  `json:"oldLevel"`                  // 变更前等级，0 至 6。
	NewLevel         uint8  `json:"newLevel"`                  // 变更后等级，0 至 6。
	GrowthVersion    uint64 `json:"growthVersion,string"`      // 变更后的成长快照版本。
	ConfigVersion    uint64 `json:"levelConfigVersion,string"` // 本次计算使用的等级配置版本。
}

// EventName 返回当前等级事实的固定路由名，调用方须使用已定义的三种事件常量。
func (hgEvent HGLevelChanged) EventName() string { return hgEvent.Change }

// EventKey 沿用用户分区键，便于按版本顺序处理等级变化。
func (hgEvent HGLevelChanged) EventKey() string { return hgEvent.UserID }
