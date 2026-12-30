package membership

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"MLC_GO/internal/events"
	membershipevents "MLC_GO/internal/events/membership"
	"MLC_GO/internal/modules/membership/model"
	"MLC_GO/internal/modules/membership/repository"
	hgkafka "MLC_GO/internal/pkg/kafka"
)

type hgGrowthCall struct {
	eventID string
	fact    repository.HGRewardFact
	order   membershipevents.HGOrderGrowthChanged
	zone    *time.Location
}

type hgGrowthStoreStub struct {
	calls []hgGrowthCall
	errs  []error
}

func (s *hgGrowthStoreStub) pop() error {
	index := len(s.calls) - 1
	if index < len(s.errs) && s.errs[index] != nil {
		return s.errs[index]
	}
	return nil
}

func (s *hgGrowthStoreStub) HGGrantGrowth(_ context.Context, fact repository.HGRewardFact, zone *time.Location) (model.HGRewardResult, error) {
	s.calls = append(s.calls, hgGrowthCall{eventID: fact.EventID, fact: fact, zone: zone})
	return model.HGRewardResult{Delta: 5}, s.pop()
}

func (s *hgGrowthStoreStub) HGSyncOrderGrowth(_ context.Context, eventID string, event membershipevents.HGOrderGrowthChanged, zone *time.Location) (model.HGRewardResult, error) {
	s.calls = append(s.calls, hgGrowthCall{eventID: eventID, order: event, zone: zone})
	return model.HGRewardResult{Delta: 5}, s.pop()
}

func hgQualifiedEnvelope(t *testing.T, event membershipevents.HGGrowthQualified) events.EventEnvelope {
	t.Helper()
	if event.EventMeta.Version == 0 {
		event.EventMeta = events.EventMeta{Version: events.EventVersionV1, SourceService: events.SourceServiceMLC, Timestamp: time.Now().UnixMilli()}
	}
	envelope, err := events.NewEnvelope(event)
	if err != nil {
		t.Fatal(err)
	}
	return envelope
}

func hgValidQualified() membershipevents.HGGrowthQualified {
	return membershipevents.HGGrowthQualified{
		EventMeta: events.EventMeta{Version: events.EventVersionV1, SourceService: events.SourceServiceMLC, Timestamp: time.Now().UnixMilli()},
		UserID:    "HGUSR_01JZ4M9T5P4P4CH7B4Y4QXAK8B", RuleCode: "video_like", SourceType: "VIDEO",
		SourceID: "video-2026-12-30", OccurredAt: time.Date(2026, 12, 30, 1, 2, 3, 0, time.UTC),
	}
}

func TestHGGrowthConsumerGrantsQualifiedSources(t *testing.T) {
	zone, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	store := &hgGrowthStoreStub{}
	event := hgValidQualified()
	envelope := hgQualifiedEnvelope(t, event)
	if err := HGNewGrowthConsumer(store, zone).Handle(context.Background(), envelope); err != nil {
		t.Fatal(err)
	}
	if len(store.calls) != 1 || store.calls[0].fact.RuleCode != "video_like" || store.calls[0].fact.SourceType != "VIDEO" ||
		store.calls[0].fact.EventID != envelope.EventID || store.calls[0].fact.SpendCent != 0 || store.calls[0].zone != zone {
		t.Fatalf("错误的发放参数: %+v", store.calls)
	}
}

func TestHGGrowthConsumerTerminatesMissingUserAndRule(t *testing.T) {
	zone := time.UTC
	for _, err := range []error{repository.HGErrUserNotFound, repository.HGErrRuleNotFound, repository.HGErrOrderGrowthMismatch, sql.ErrNoRows} {
		store := &hgGrowthStoreStub{errs: []error{err}}
		got := HGNewGrowthConsumer(store, zone).Handle(context.Background(), hgQualifiedEnvelope(t, hgValidQualified()))
		if !hgkafka.HGIsTerminalError(got) {
			t.Fatalf("不存在用户或规则异常必须终止重试并进入死信：%v", got)
		}
	}
}

func TestHGGrowthConsumerRejectsUnimplementedSources(t *testing.T) {
	for _, rule := range []string{"daily_login", "profile_complete", "video_publish", "identity_verified", "video_watch"} {
		event := hgValidQualified()
		event.RuleCode, event.SourceType = rule, "VIDEO"
		err := HGNewGrowthConsumer(&hgGrowthStoreStub{}, time.UTC).Handle(context.Background(), hgQualifiedEnvelope(t, event))
		if !hgkafka.HGIsTerminalError(err) {
			t.Fatalf("未接入权威生产者的规则不得发奖：rule=%s err=%v", rule, err)
		}
	}
}

func TestHGGrowthConsumerRejectsUntrustedQualifiedFacts(t *testing.T) {
	valid := hgQualifiedEnvelope(t, hgValidQualified())
	cases := []struct {
		name  string
		apply func(*events.EventEnvelope)
	}{
		{"generic rejects order_completed", func(e *events.EventEnvelope) {
			var v membershipevents.HGGrowthQualified
			_ = json.Unmarshal(e.Payload, &v)
			v.RuleCode, v.SourceType = "order_completed", "ORDER"
			*e = hgQualifiedEnvelope(t, v)
		}},
		{"generic rejects checkin", func(e *events.EventEnvelope) {
			var v membershipevents.HGGrowthQualified
			_ = json.Unmarshal(e.Payload, &v)
			v.RuleCode, v.SourceType = "daily_checkin", "CHECKIN"
			*e = hgQualifiedEnvelope(t, v)
		}},
		{"mismatched rule source", func(e *events.EventEnvelope) {
			var v membershipevents.HGGrowthQualified
			_ = json.Unmarshal(e.Payload, &v)
			v.RuleCode, v.SourceType = "video_like", "LOGIN"
			*e = hgQualifiedEnvelope(t, v)
		}},
		{"unimplemented daily_login rejected", func(e *events.EventEnvelope) {
			var v membershipevents.HGGrowthQualified
			_ = json.Unmarshal(e.Payload, &v)
			v.RuleCode, v.SourceType = "daily_login", "LOGIN"
			*e = hgQualifiedEnvelope(t, v)
		}},
		{"non zero spend on fixed rule", func(e *events.EventEnvelope) {
			var v membershipevents.HGGrowthQualified
			_ = json.Unmarshal(e.Payload, &v)
			v.SpendCent = 1000
			*e = hgQualifiedEnvelope(t, v)
		}},
		{"event key differs from user", func(e *events.EventEnvelope) { e.EventKey = "other-user" }},
		{"envelope version differs", func(e *events.EventEnvelope) { e.Version = 2 }},
		{"payload version differs", func(e *events.EventEnvelope) {
			var v membershipevents.HGGrowthQualified
			_ = json.Unmarshal(e.Payload, &v)
			v.Version = 2
			*e = hgQualifiedEnvelope(t, v)
		}},
		{"source service differs", func(e *events.EventEnvelope) { e.SourceService = "untrusted-client" }},
		{"missing event id", func(e *events.EventEnvelope) { e.EventID = "" }},
		{"zero occurred at", func(e *events.EventEnvelope) {
			var v membershipevents.HGGrowthQualified
			_ = json.Unmarshal(e.Payload, &v)
			v.OccurredAt = time.Time{}
			*e = hgQualifiedEnvelope(t, v)
		}},
		{"invalid source id", func(e *events.EventEnvelope) {
			var v membershipevents.HGGrowthQualified
			_ = json.Unmarshal(e.Payload, &v)
			v.SourceID = "bad source id!"
			*e = hgQualifiedEnvelope(t, v)
		}},
		{"broken json", func(e *events.EventEnvelope) { e.Payload = json.RawMessage(`{"userId":`) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &hgGrowthStoreStub{}
			envelope := valid
			tc.apply(&envelope)
			err := HGNewGrowthConsumer(store, time.UTC).Handle(context.Background(), envelope)
			if err == nil || !hgkafka.HGIsTerminalError(err) || len(store.calls) != 0 {
				t.Fatalf("应判为不可重试并拒绝调用仓储: err=%v calls=%d", err, len(store.calls))
			}
		})
	}
}

func TestHGGrowthConsumerIgnoresOtherDomainEvents(t *testing.T) {
	store := &hgGrowthStoreStub{}
	if err := HGNewGrowthConsumer(store, time.UTC).Handle(context.Background(), events.EventEnvelope{EventName: "membership.experience.changed"}); err != nil {
		t.Fatal(err)
	}
	if len(store.calls) != 0 {
		t.Fatal("不得处理成长奖励自身的结果事件，避免自循环")
	}
}

func TestHGGrowthConsumerRetriesRepositoryFailureWithSameEventID(t *testing.T) {
	transient := errors.New("模拟事务提交前锁等待超时")
	store := &hgGrowthStoreStub{errs: []error{transient, nil}}
	zone, _ := time.LoadLocation("Asia/Shanghai")
	consumer := HGNewGrowthConsumer(store, zone)
	envelope := hgQualifiedEnvelope(t, hgValidQualified())
	// 模拟 Kafka 重投：EventID 保持信封原值，外层重编码元数据不同。
	replay := envelope
	replay.Timestamp++
	if err := consumer.Handle(context.Background(), envelope); !errors.Is(err, transient) || hgkafka.HGIsTerminalError(err) {
		t.Fatalf("数据库临时失败必须非终止返回以触发原位重试: %v", err)
	}
	if err := consumer.Handle(context.Background(), replay); err != nil {
		t.Fatalf("重投成功: %v", err)
	}
	if len(store.calls) != 2 || store.calls[0].eventID != store.calls[1].eventID || store.calls[0].eventID != envelope.EventID {
		t.Fatalf("重投未复用稳定 EventID: %+v", store.calls)
	}
}

func TestHGGrowthConsumerClassifiesReplayConflictAsTerminal(t *testing.T) {
	store := &hgGrowthStoreStub{errs: []error{repository.HGErrReplayConflict}}
	err := HGNewGrowthConsumer(store, time.UTC).Handle(context.Background(), hgQualifiedEnvelope(t, hgValidQualified()))
	if !errors.Is(err, repository.HGErrReplayConflict) || !hgkafka.HGIsTerminalError(err) {
		t.Fatalf("同一 EventID 绑定不同业务事实不应无限重试: %v", err)
	}
}

func hgOrderEnvelope(t *testing.T, event membershipevents.HGOrderGrowthChanged) events.EventEnvelope {
	t.Helper()
	if event.EventMeta.Version == 0 {
		event.EventMeta = events.EventMeta{Version: events.EventVersionV1, SourceService: events.SourceServiceMLC, Timestamp: time.Now().UnixMilli()}
	}
	envelope, err := events.NewEnvelope(event)
	if err != nil {
		t.Fatal(err)
	}
	return envelope
}

func hgValidOrder() membershipevents.HGOrderGrowthChanged {
	completed := time.Date(2026, 12, 29, 8, 0, 0, 0, time.UTC)
	return membershipevents.HGOrderGrowthChanged{
		EventMeta: events.EventMeta{Version: events.EventVersionV1, SourceService: events.SourceServiceMLC, Timestamp: completed.UnixMilli()},
		UserID:    "HGUSR_01JZ4M9T5P4P4CH7B4Y4QXAK8B", OrderID: "ORD_01JZ4M9T5P4P4CH7B4Y4QXAK8B", OrderVersion: 1,
		CompletedAt: completed, CompletionCent: 25900, NetCent: 25900, OccurredAt: completed,
	}
}

func TestHGGrowthConsumerDispatchesOrderCompletionAndRefunds(t *testing.T) {
	completion := hgValidOrder()
	partial := completion
	partial.OrderVersion, partial.NetCent, partial.RefundID = 2, 15900, "REF_01JZ4M9T5P4P4CH7B4Y4QXAK8B"
	partial.OccurredAt = partial.OccurredAt.Add(time.Hour)
	full := partial
	full.OrderVersion, full.NetCent = 3, 0
	for _, event := range []membershipevents.HGOrderGrowthChanged{completion, partial, full} {
		store := &hgGrowthStoreStub{}
		envelope := hgOrderEnvelope(t, event)
		if err := HGNewGrowthConsumer(store, time.UTC).Handle(context.Background(), envelope); err != nil {
			t.Fatal(err)
		}
		if len(store.calls) != 1 || store.calls[0].eventID != envelope.EventID ||
			store.calls[0].order.OrderID != event.OrderID || store.calls[0].order.NetCent != event.NetCent {
			t.Fatalf("订单事实未走独立同步入口: %+v", store.calls)
		}
	}
}

func TestHGGrowthConsumerRejectsInvalidOrderFacts(t *testing.T) {
	cases := []struct {
		name  string
		apply func(*events.EventEnvelope)
	}{
		{"zero version", func(e *events.EventEnvelope) {
			v := hgValidOrder()
			v.OrderVersion = 0
			*e = hgOrderEnvelope(t, v)
		}},
		{"net exceeds completion", func(e *events.EventEnvelope) {
			v := hgValidOrder()
			v.NetCent = v.CompletionCent + 1
			*e = hgOrderEnvelope(t, v)
		}},
		{"occurred before completion", func(e *events.EventEnvelope) {
			v := hgValidOrder()
			v.OccurredAt = v.CompletedAt.Add(-time.Second)
			*e = hgOrderEnvelope(t, v)
		}},
		{"wrong user key", func(e *events.EventEnvelope) { e.EventKey = "another-user" }},
		{"refund id malformed", func(e *events.EventEnvelope) {
			v := hgValidOrder()
			v.RefundID = "bad refund id!"
			*e = hgOrderEnvelope(t, v)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &hgGrowthStoreStub{}
			envelope := hgOrderEnvelope(t, hgValidOrder())
			tc.apply(&envelope)
			err := HGNewGrowthConsumer(store, time.UTC).Handle(context.Background(), envelope)
			if err == nil || !hgkafka.HGIsTerminalError(err) || len(store.calls) != 0 {
				t.Fatalf("无效订单事实应进 DLQ 而不调用仓储: err=%v calls=%d", err, len(store.calls))
			}
		})
	}
}
