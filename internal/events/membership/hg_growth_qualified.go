package membership

import (
	"time"

	"MLC_GO/internal/events"
)

const HGGrowthQualifiedEvent = "membership.growth.qualified" // 可信业务来源确认的成长资格事件。

// HGGrowthQualified 是各业务事务写入 Outbox 的 v1 资格事实，奖励数量由会员规则计算。
type HGGrowthQualified struct {
	events.EventMeta           // EventEnvelope 元数据，供追踪和协议校验。
	UserID           string    `json:"userId"`            // 权威业务主体和 Kafka 分区键。
	RuleCode         string    `json:"ruleCode"`          // 业务生产者允许触发的规则稳定编码。
	SourceType       string    `json:"sourceType"`        // 服务端业务事实类别。
	SourceID         string    `json:"sourceId"`          // 业务稳定标识，重复投递保持一致。
	OccurredAt       time.Time `json:"occurredAt"`        // 业务权威发生时刻，UTC。
	SpendCent        uint64    `json:"spendCent,string"`   // 合格 CNY 实付整数分，固定奖励使用 0。
}

// EventName 返回成长资格事件路由名。
func (e HGGrowthQualified) EventName() string { return HGGrowthQualifiedEvent }

// EventKey 按业务主体分区，保留同主题同用户的事实顺序。
func (e HGGrowthQualified) EventKey() string { return e.UserID }
