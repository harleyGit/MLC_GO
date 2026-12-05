package commerce

import "MLC_GO/internal/events"

const HGProductChangedEvent = "mall.product.changed" // V1 商品版本通知，共享业务 topic。

// HGCatalogEvent 是商品 Outbox 事件，只传权威商品键和已提交版本，不携带用户与价格库存。
type HGCatalogEvent struct {
	events.EventMeta
	ProductID      string `json:"productId"`      // 商品聚合和 Kafka 分区键。
	ProductVersion uint64 `json:"productVersion"` // MySQL 同事务的商品版本，不是 Kafka offset。
}

// EventName 返回统一发件箱协议中稳定的消息类型。
func (e HGCatalogEvent) EventName() string { return HGProductChangedEvent }

// EventKey 使同一商品路由到相同 Kafka 分区。
func (e HGCatalogEvent) EventKey() string { return e.ProductID }
