package membership

import (
	"time"

	"MLC_GO/internal/events"
)

const HGSubscriptionChangedEvent = "membership.subscription.changed" // 付费会员开通、续期、升级、撤销与到期事实。

// HGSubscriptionChanged 是 EventEnvelope v1 订阅状态事件，按 user_id 分区保序，订阅者据此刷新缓存。
type HGSubscriptionChanged struct {
	events.EventMeta           // 事件元数据。
	UserID           string    `json:"userId"`         // 受影响用户，也是分区键。
	OrderID          string    `json:"orderId"`        // 来源订单；到期事件可为空。
	ChangeType       string    `json:"changeType"`     // ACTIVATE、RENEW、UPGRADE、REVOKE 或 EXPIRE。
	MembershipType   string    `json:"membershipType"` // 变更后有效档位，过期后为 normal。
	EffectiveAt      time.Time `json:"effectiveAt"`    // 生效时间 UTC。
	ExpireAt         time.Time `json:"expireAt"`       // 到期时间 UTC。
	SubscriptionVer  uint64    `json:"version,string"` // 权威订阅版本，供客户端去旧。
}

// EventName 返回订阅状态事件名。
func (e HGSubscriptionChanged) EventName() string { return HGSubscriptionChangedEvent }

// EventKey 按用户分区，保证同一用户付费状态事件顺序。
func (e HGSubscriptionChanged) EventKey() string { return e.UserID }
