package commerce_catalog

import (
	"MLC_GO/internal/events"
	commerceevents "MLC_GO/internal/events/commerce"
	hgkafka "MLC_GO/internal/pkg/kafka"
	"context"
	"encoding/json"
	"errors"
	"time"
)

// HGProjector 只接受 Kafka 中的商品版本游标，由权威存储决定是否重算投影。
type HGProjector interface {
	HGProjectCatalogEvent(context.Context, string, string, uint64) error
}

type hgGovernanceProjector interface {
	HGProjectGovernanceEvent(context.Context, commerceevents.HGGovernanceEvent, string) error
}

// HGConsumer 从共享业务 topic 筛选商品事件，其他领域不受影响。
type HGConsumer struct {
	store HGProjector // MySQL Inbox 与投影会在一个事务里提交。
}

// HGNewConsumer 装配有界的商品投影消费处理器。
func HGNewConsumer(store HGProjector) *HGConsumer { return &HGConsumer{store: store} }

// Handle 按版本与商品键校验事件；MySQL 写入未确认时传播错误，不提交 offset。
func (c *HGConsumer) Handle(ctx context.Context, envelope events.EventEnvelope) error {
	if commerceevents.HGGovernanceTarget(envelope.EventName) != "" {
		return c.hgHandleGovernance(ctx, envelope)
	}
	if envelope.EventName != commerceevents.HGProductChangedEvent {
		return nil
	}
	if c.store == nil {
		return errors.New("缺少商品投影存储")
	}
	var event commerceevents.HGCatalogEvent
	if envelope.Version != events.EventVersionV1 || envelope.SourceService != events.SourceServiceMLC ||
		!hgCatalogID(envelope.EventID) || len(envelope.Payload) > 1024 ||
		json.Unmarshal(envelope.Payload, &event) != nil || event.ProductVersion == 0 ||
		!hgCatalogID(event.ProductID) || event.ProductID != envelope.EventKey || event.Version != envelope.Version {
		return hgkafka.HGNewTerminalError(errors.New("无效的商品版本事件"))
	}
	call, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return c.store.HGProjectCatalogEvent(call, event.ProductID, envelope.EventID, event.ProductVersion)
}

func (c *HGConsumer) hgHandleGovernance(ctx context.Context, envelope events.EventEnvelope) error {
	store, ok := c.store.(hgGovernanceProjector)
	if !ok {
		return errors.New("缺少商城治理 Inbox")
	}
	var event commerceevents.HGGovernanceEvent
	if envelope.Version != events.EventVersionV1 || envelope.SourceService != events.SourceServiceMLC ||
		!hgCatalogID(envelope.EventID) || len(envelope.Payload) > 1024 ||
		json.Unmarshal(envelope.Payload, &event) != nil || !hgCatalogID(event.EntityID) || event.AuditID == 0 ||
		event.Action != envelope.EventName || event.EntityID != envelope.EventKey || event.Version != envelope.Version {
		return hgkafka.HGNewTerminalError(errors.New("无效的商城治理事件"))
	}
	call, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err := store.HGProjectGovernanceEvent(call, event, envelope.EventID)
	if errors.Is(err, commerceevents.ErrHGMissingGovernanceAudit) {
		return hgkafka.HGNewTerminalError(err)
	}
	return err
}

func hgCatalogID(value string) bool {
	if value == "" || len(value) > 64 {
		return false
	}
	for _, c := range value {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}
