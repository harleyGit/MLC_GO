package kafka

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"testing"
	"time"

	"MLC_GO/internal/consumer"
	membershipconsumer "MLC_GO/internal/consumer/membership"
	"MLC_GO/internal/events"
	membershipevents "MLC_GO/internal/events/membership"
	"MLC_GO/internal/modules/membership/model"
	"MLC_GO/internal/modules/membership/repository"
	HGKafkaPackage "MLC_GO/internal/pkg/kafka"

	"github.com/twmb/franz-go/pkg/kgo"
)

type hgRuntimeGrowthStoreStub struct {
	granted []repository.HGRewardFact
	errs    []error
}

func (s *hgRuntimeGrowthStoreStub) HGGrantGrowth(_ context.Context, fact repository.HGRewardFact, _ *time.Location) (model.HGRewardResult, error) {
	s.granted = append(s.granted, fact)
	if index := len(s.granted) - 1; index < len(s.errs) {
		return model.HGRewardResult{}, s.errs[index]
	}
	return model.HGRewardResult{Delta: 5}, nil
}

func (s *hgRuntimeGrowthStoreStub) HGSyncOrderGrowth(_ context.Context, _ string, _ membershipevents.HGOrderGrowthChanged, _ *time.Location) (model.HGRewardResult, error) {
	return model.HGRewardResult{Delta: 5}, nil
}

func TestNewRuntimeMembershipGrowthRegistrationAndManualCommit(t *testing.T) {
	store := &hgRuntimeGrowthStoreStub{}
	runtime, err := NewRuntime(context.Background(), HGKafkaPackage.HGClusterConfig{
		Brokers: []string{"127.0.0.1:19092"},
		Topics:  []string{"mlc.domain.events", "mlc.other.topic"},
		Consumers: HGKafkaPackage.HGConsumerGroupConfigs{
			MembershipGrowth: HGKafkaPackage.HGConsumerConfig{Enabled: true, GroupID: "mlc-membership-growth-test", ClientID: "membership-growth-test"},
		},
	}, RuntimeDependencies{MembershipGrowth: store, MembershipZone: time.UTC})
	if err != nil {
		t.Fatalf("NewRuntime() error = %v", err)
	}
	defer runtime.Close()
	if len(runtime.workers) != 1 || runtime.workers[0].name != "membership_growth" {
		t.Fatalf("workers = %+v, want single membership_growth worker", runtime.workers)
	}
	client := runtime.workers[0].client
	if got := client.OptValue(kgo.ConsumerGroup); got != "mlc-membership-growth-test" {
		t.Fatalf("ConsumerGroup = %#v", got)
	}
	if got := client.OptValue(kgo.DisableAutoCommit); got != true {
		t.Fatalf("DisableAutoCommit = %#v, 会员成长必须手动提交位点", got)
	}
	if got := client.OptValue(kgo.ConsumeTopics); !reflect.DeepEqual(got, map[string]*regexp.Regexp{"mlc.domain.events": nil}) {
		t.Fatalf("会员成长组不得订阅非 Outbox 主 topic: %#v", got)
	}
	if got := client.OptValue(kgo.BlockRebalanceOnPoll); got != true {
		t.Fatalf("BlockRebalanceOnPoll = %#v", got)
	}
	if got := client.OptValue(kgo.ConsumeResetOffset); !reflect.DeepEqual(got, kgo.NewOffset().AtStart()) {
		t.Fatalf("新消费组应支持无位点时从头重放 Outbox 并以 Inbox 去重: %#v", got)
	}
}

func TestNewRuntimeRejectsMembershipGrowthWithoutAuthorityDependencies(t *testing.T) {
	base := HGKafkaPackage.HGClusterConfig{
		Brokers: []string{"127.0.0.1:19092"}, Topics: []string{"mlc.domain.events"},
		Consumers: HGKafkaPackage.HGConsumerGroupConfigs{
			MembershipGrowth: HGKafkaPackage.HGConsumerConfig{Enabled: true, GroupID: "membership-missing-dep"},
		},
	}
	if _, err := NewRuntime(context.Background(), base, RuntimeDependencies{MembershipZone: time.UTC}); err == nil {
		t.Fatal("缺少权威仓储时不允许创建会员成长 worker")
	}
	if _, err := NewRuntime(context.Background(), base, RuntimeDependencies{MembershipGrowth: &hgRuntimeGrowthStoreStub{}}); err == nil {
		t.Fatal("缺少业务时区时不允许创建会员成长 worker")
	}
}

func TestDomainEventRecordHandlerRecoversMembershipGrowthAfterRetry(t *testing.T) {
	fact := membershipevents.HGGrowthQualified{
		EventMeta: events.EventMeta{Version: events.EventVersionV1, SourceService: events.SourceServiceMLC, Timestamp: time.Now().UnixMilli()},
		UserID:    "user-recover-1", RuleCode: "video_publish", SourceType: "VIDEO", SourceID: "video-1",
		OccurredAt: time.Date(2026, 12, 30, 4, 5, 6, 0, time.UTC),
	}
	payload, err := json.Marshal(fact)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(events.EventEnvelope{
		EventID: "event-grow-recover-1", EventName: membershipevents.HGGrowthQualifiedEvent, EventKey: fact.UserID,
		Version: events.EventVersionV1, SourceService: events.SourceServiceMLC, Timestamp: fact.Timestamp, Payload: payload,
	})
	if err != nil {
		t.Fatal(err)
	}
	transient := errors.New("模拟 MySQL 锁等待超时")
	store := &hgRuntimeGrowthStoreStub{errs: []error{transient, nil}}
	handle := hgDomainEventRecordHandler(hgRuntimeDeliveryCheckHandler{
		inner: membershipconsumer.HGNewGrowthConsumer(store, time.UTC),
	})
	record := &kgo.Record{Topic: "mlc.domain.events", Partition: 3, Offset: 17, Key: []byte(fact.UserID), Value: raw}
	ctx := context.Background()

	firstErr := handle(ctx, record)
	if !errors.Is(firstErr, transient) || HGKafkaPackage.HGIsTerminalError(firstErr) {
		t.Fatalf("首次事务失败必须为非终止错误，由 consumeLoop 回退 SetOffsets 重拉: %v", firstErr)
	}
	if err := handle(ctx, record); err != nil {
		t.Fatalf("位点回退后同一条 Kafka record 重投应成功: %v", err)
	}
	if len(store.granted) != 2 || store.granted[0].EventID != "event-grow-recover-1" || store.granted[1].EventID != store.granted[0].EventID {
		t.Fatalf("重投必须沿用持久 EventID 供仓储 Inbox 幂等: %+v", store.granted)
	}
}

type hgRuntimeDeliveryCheckHandler struct{ inner consumer.Handler }

func (h hgRuntimeDeliveryCheckHandler) Handle(ctx context.Context, envelope events.EventEnvelope) error {
	if delivery, ok := consumer.DeliveryFromContext(ctx); !ok || delivery.Partition != 3 || delivery.Offset != 17 {
		return errors.New("未透传 Kafka 位点上下文")
	}
	return h.inner.Handle(ctx, envelope)
}
