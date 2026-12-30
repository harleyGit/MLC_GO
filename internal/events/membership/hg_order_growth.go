package membership

import (
	"time"

	"MLC_GO/internal/events"
)

const HGOrderGrowthEvent = "membership.growth.order_changed" // 订单完成或退款后请求同步权威成长事实。

// HGOrderGrowthChanged 是 EventEnvelope v1 订单成长事实。消费者必须从权威表补读最新进度。
type HGOrderGrowthChanged struct {
	events.EventMeta           // 现有信封追踪字段。
	UserID           string    `json:"userId"`                // 权威买家及分区键。
	OrderID          string    `json:"orderId"`               // 原订单业务标识。
	OrderVersion     uint64    `json:"orderVersion,string"`   // 当次完成或退款后的原订单版本。
	CompletedAt      time.Time `json:"completedAt"`           // 确认收货 UTC 时刻。
	CompletionCent   uint64    `json:"completionCent,string"` // 确认收货时的整数净支付分。
	NetCent          uint64    `json:"netCent,string"`        // 当次变化后的整数净支付分。
	RefundID         string    `json:"refundId,omitempty"`    // 本次售后退款业务 ID，确认收货为空。
	OccurredAt       time.Time `json:"occurredAt"`            // 当前状态事实发生的 UTC 时刻。
}

// EventName 返回订单成长消费路由名。
func (e HGOrderGrowthChanged) EventName() string { return HGOrderGrowthEvent }

// EventKey 统一按受影响的买家分区。
func (e HGOrderGrowthChanged) EventKey() string { return e.UserID }
