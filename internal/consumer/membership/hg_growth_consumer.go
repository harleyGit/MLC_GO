package membership

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"MLC_GO/internal/events"
	membershipevents "MLC_GO/internal/events/membership"
	"MLC_GO/internal/modules/membership/model"
	"MLC_GO/internal/modules/membership/repository"
	hgkafka "MLC_GO/internal/pkg/kafka"
)

var (
	hgGrowthFactID       = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,64}$`)
	hgInvalidGrowthEvent = hgkafka.HGNewTerminalError(errors.New("无效的会员成长事实事件"))
)

// HGGrowthStore 在权威库事务中按事件 ID 和业务范围幂等维护成长奖励。
type HGGrowthStore interface {
	HGGrantGrowth(context.Context, repository.HGRewardFact, *time.Location) (model.HGRewardResult, error)
	HGSyncOrderGrowth(context.Context, string, membershipevents.HGOrderGrowthChanged, *time.Location) (model.HGRewardResult, error)
}

// HGGrowthConsumer 从共享领域主题处理可信的会员成长事实。
type HGGrowthConsumer struct {
	store HGGrowthStore  // 权威 MySQL 仓储，成功返回表示事务已提交。
	zone  *time.Location // 会员业务时区，用于划分每日奖励边界。
}

// HGNewGrowthConsumer 装配复用 Kafka 手动位点的成长事实处理器。
func HGNewGrowthConsumer(store HGGrowthStore, zone *time.Location) *HGGrowthConsumer {
	return &HGGrowthConsumer{store: store, zone: zone}
}

// Handle 校验 v1 事实，按原始事件 ID 调用权威事务；临时失败交给 Runtime 原位重试。
func (c *HGGrowthConsumer) Handle(ctx context.Context, envelope events.EventEnvelope) error {
	if envelope.EventName != membershipevents.HGGrowthQualifiedEvent && envelope.EventName != membershipevents.HGOrderGrowthEvent {
		return nil
	}
	if c.store == nil || c.zone == nil {
		return errors.New("会员成长消费者缺少权威库或业务时区")
	}
	if envelope.Version != events.EventVersionV1 || envelope.SourceService != events.SourceServiceMLC ||
		!hgGrowthFactID.MatchString(envelope.EventID) || len(envelope.Payload) > 4096 {
		return hgInvalidGrowthEvent
	}
	call, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var err error
	if envelope.EventName == membershipevents.HGGrowthQualifiedEvent {
		err = c.hgGrantQualifiedGrowth(call, envelope)
	} else {
		err = c.hgSyncOrderGrowth(call, envelope)
	}
	if errors.Is(err, repository.HGErrReplayConflict) || errors.Is(err, repository.HGErrUserNotFound) ||
		errors.Is(err, repository.HGErrRuleNotFound) || errors.Is(err, repository.HGErrOrderGrowthMismatch) ||
		errors.Is(err, sql.ErrNoRows) {
		// 用户已注销、规则不存在或事实与权威状态冲突无法原地重试，写 DLQ 后推进位点，避免卡死分区。
		return hgkafka.HGNewTerminalError(err)
	}
	return err
}

func (c *HGGrowthConsumer) hgGrantQualifiedGrowth(ctx context.Context, envelope events.EventEnvelope) error {
	var event membershipevents.HGGrowthQualified
	if json.Unmarshal(envelope.Payload, &event) != nil || !hgGrowthIdentity(envelope, event.UserID, event.EventMeta) ||
		!hgGrowthFactID.MatchString(event.SourceID) || event.OccurredAt.IsZero() || event.SpendCent != 0 || !hgQualifiedGrowthSource(event) {
		return hgInvalidGrowthEvent
	}
	_, err := c.store.HGGrantGrowth(ctx, repository.HGRewardFact{
		UserID: event.UserID, EventID: envelope.EventID, RuleCode: event.RuleCode,
		SourceType: event.SourceType, SourceID: event.SourceID, OccurredAt: event.OccurredAt,
	}, c.zone)
	return err
}

func (c *HGGrowthConsumer) hgSyncOrderGrowth(ctx context.Context, envelope events.EventEnvelope) error {
	var event membershipevents.HGOrderGrowthChanged
	if json.Unmarshal(envelope.Payload, &event) != nil || !hgGrowthIdentity(envelope, event.UserID, event.EventMeta) ||
		!hgGrowthFactID.MatchString(event.OrderID) || event.OrderVersion == 0 || event.CompletedAt.IsZero() ||
		event.OccurredAt.IsZero() || event.OccurredAt.Before(event.CompletedAt) || event.NetCent > event.CompletionCent {
		return hgInvalidGrowthEvent
	}
	// 权威仓储按买家和订单补读最新净额，部分退款和多次售后不能在此假设单次关系。
	if event.RefundID != "" && !hgGrowthFactID.MatchString(event.RefundID) {
		return hgInvalidGrowthEvent
	}
	_, err := c.store.HGSyncOrderGrowth(ctx, envelope.EventID, event, c.zone)
	return err
}

func hgGrowthIdentity(envelope events.EventEnvelope, userID string, meta events.EventMeta) bool {
	return meta.Version == envelope.Version && meta.SourceService == envelope.SourceService && userID == envelope.EventKey &&
		userID != "" && userID == strings.TrimSpace(userID) && utf8.RuneCountInString(userID) <= 255
}

// hgQualifiedGrowthSource 只放行已实现权威生产者校验的规则，未接权威事实的规则一律拒绝进入发奖。
func hgQualifiedGrowthSource(event membershipevents.HGGrowthQualified) bool {
	return event.RuleCode == "video_like" && event.SourceType == "VIDEO"
}
