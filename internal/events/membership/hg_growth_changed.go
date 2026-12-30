package membership

import "MLC_GO/internal/events"

const HGGrowthChangedEvent = "membership.experience.changed" // EventEnvelope v1 中的成长状态事实。

// HGGrowthChanged 是已提交成长变更的 v1 事件，消费者按版本刷新或补读。
type HGGrowthChanged struct {
	events.EventMeta        // 统一事件元数据，包含协议版本和请求追踪。
	UserID           string `json:"userId"`                // 受影响用户，也是 Kafka 分区键。
	ProfileVersion   uint64 `json:"profileVersion,string"` // 权威成长快照版本，按用户递增。
	Experience       uint64 `json:"experience,string"`     // 变更后累计整数 EXP。
	Delta            int64  `json:"delta,string"`          // 本次实际变化的整数 EXP。
	LevelBefore      uint8  `json:"levelBefore"`           // 变更前等级，0 至 6。
	LevelAfter       uint8  `json:"levelAfter"`            // 变更后等级，0 至 6。
}

// EventName 返回成长状态事件的固定路由名。
func (e HGGrowthChanged) EventName() string { return HGGrowthChangedEvent }

// EventKey 返回用户分区键，不以请求 ID 打散同一用户的事件。
func (e HGGrowthChanged) EventKey() string { return e.UserID }
