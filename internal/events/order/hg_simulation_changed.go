package order

import "MLC_GO/internal/events"

const HGSimTradeChangedEvent = "mall.sim_trade.changed" // 隔离模拟交易状态变更，版本化 `EventEnvelope`。

// HGSimTradeChanged 是投影失效用的 Kafka/Outbox 事件，不携带买家地址、凭证或资金结果详情。
type HGSimTradeChanged struct {
	events.EventMeta        // 复用事件协议版本及可用的追踪标识。
	OrderID          string `json:"orderId"`                 // 业务聚合 ID，作为固定分区键。
	OrderVersion     uint64 `json:"aggregateVersion,string"` // 权威状态版本，正整数。
	Kind             string `json:"kind"`                    // 稳定的变更动作，由领域命令生成。
}

func (e HGSimTradeChanged) EventName() string { return HGSimTradeChangedEvent }
func (e HGSimTradeChanged) EventKey() string  { return e.OrderID }

const HGSimBankDecidedEvent = "mall.sim_bank.decided" // 模拟银行审批终态；公开队列不传账户、金额或凭据。

// HGSimBankDecided 是通知中心用于回查隔离审批事实的 Outbox/Kafka V1 载荷。
type HGSimBankDecided struct {
	events.EventMeta        // 复用消息信封协议和链路标识。
	ApprovalID       string `json:"approvalId"` // 权威审批 ID，兼作固定路由键。
}

func (e HGSimBankDecided) EventName() string { return HGSimBankDecidedEvent }
func (e HGSimBankDecided) EventKey() string  { return e.ApprovalID }
