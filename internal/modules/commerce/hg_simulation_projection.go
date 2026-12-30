package commerce

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"MLC_GO/internal/events"
	order "MLC_GO/internal/events/order"
	"MLC_GO/internal/modules/iam"
	"MLC_GO/internal/modules/notification"
	config "MLC_GO/internal/pkg/config"
	HGKafkaPackage "MLC_GO/internal/pkg/kafka"
	q "MLC_GO/internal/pkg/mysql/queries"
	permission "MLC_GO/internal/pkg/permission"
)

const hgSimProjectionConsumer = "commerce_simulation"

// HGSimProjection 是真实交易事件的 Kafka 消费者。通知中心有独立持久幂等键，按当前权限确定接收人。
type HGSimProjection struct {
	store   *HGSimTradeStore        // 已确认部署登记，复用事务及 Inbox。
	notices *notification.HGService // 现有通知中心与可补读的本人实时提示。
	iam     *iam.HGService          // 校验通知接收商家的当前身份及作用域。
}

// HGNewSimProjection 只允许已登记的隔离部署使用 Kafka 投影；未就绪时启动失败。
func HGNewSimProjection(ctx context.Context, db *sql.DB, topic string, config config.HGTradeSimulationConfig, notices *notification.HGService) (*HGSimProjection, error) {
	store, err := HGNewSimTradeStore(ctx, db, topic, config)
	if err != nil {
		return nil, err
	}
	if store == nil || notices == nil {
		return nil, errors.New("模拟交易投影仅允许绑定已登记的独占库及通知中心")
	}
	return &HGSimProjection{store: store, notices: notices, iam: iam.NewHGService(iam.NewHGRepository(db))}, nil
}

// Handle 根据信封标识从主库重读权威快照，通知与投影均成功后才允许提交 Kafka offset。
func (p *HGSimProjection) Handle(ctx context.Context, envelope events.EventEnvelope) error {
	if envelope.EventName == order.HGSimBankDecidedEvent {
		return p.hgSimBankNotice(ctx, envelope)
	}
	if envelope.EventName != order.HGSimTradeChangedEvent {
		return nil
	}
	var change order.HGSimTradeChanged
	if envelope.Version != events.EventVersionV1 || envelope.SourceService != events.SourceServiceMLC ||
		!hgID(envelope.EventID) || len(envelope.Payload) > 2048 || json.Unmarshal(envelope.Payload, &change) != nil ||
		change.Version != envelope.Version || change.OrderID != envelope.EventKey || !hgID(change.OrderID) || change.OrderVersion == 0 || change.Kind == "" {
		return HGKafkaPackage.HGNewTerminalError(errors.New("模拟交易事件格式无效"))
	}
	call, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()

	var done int
	err := p.store.db.QueryRowContext(call, q.HGSimProjectionInboxReadSQL, hgSimProjectionConsumer, envelope.EventID).Scan(&done)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var buyer, shop, merchant, state string
	var version uint64
	err = p.store.db.QueryRowContext(call, q.HGSimProjectionSourceSQL, change.OrderID).Scan(&buyer, &shop, &version, &state, &merchant)
	if err != nil || version < change.OrderVersion {
		if err == nil {
			err = errors.New("模拟交易权威状态尚未达到事件版本")
		}
		return err
	}
	// 先交已有通知中心，事件+接收人幂等；在 Inbox 提交前崩溃时可安全重投。
	notice := notification.HGNotice{Category: "trade", Title: "商城订单状态更新",
		Content: "订单状态已更新，请查看订单详情确认当前进度。", TargetType: "sim_trade", TargetID: change.OrderID}
	if err = p.notices.HGDeliver(call, envelope.EventID, buyer, notice); err != nil {
		return err
	}
	if merchant != "" && merchant != buyer {
		decision, err := p.iam.Authorize(call, merchant, string(permission.HGMallOrderRead),
			iam.HGResource{ScopeType: "shop", ScopeID: shop, OwnerID: merchant, RequireOwner: true})
		if err != nil {
			return err
		}
		if decision.Allowed {
			if err = p.notices.HGDeliver(call, envelope.EventID, merchant, notice); err != nil {
				return err
			}
		}
	}
	return p.store.hgTransact(call, func(tx *sql.Tx) error {
		inserted, err := hgSimClaimInbox(call, tx, hgSimProjectionConsumer, envelope.EventID)
		if err != nil || !inserted {
			return err
		}
		_, err = tx.ExecContext(call, q.HGSimProjectionUpsertSQL, change.OrderID, version, state)
		return err
	})
}

func (p *HGSimProjection) hgSimBankNotice(ctx context.Context, envelope events.EventEnvelope) error {
	var decision order.HGSimBankDecided
	if envelope.Version != events.EventVersionV1 || envelope.SourceService != events.SourceServiceMLC ||
		!hgID(envelope.EventID) || len(envelope.EventID) > 59 || len(envelope.Payload) > 1024 || json.Unmarshal(envelope.Payload, &decision) != nil ||
		decision.Version != envelope.Version || decision.ApprovalID != envelope.EventKey || !hgID(decision.ApprovalID) {
		return HGKafkaPackage.HGNewTerminalError(errors.New("模拟银行审批事件格式无效"))
	}
	call, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	var done int
	err := p.store.db.QueryRowContext(call, q.HGSimProjectionInboxReadSQL, hgSimProjectionConsumer, envelope.EventID).Scan(&done)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var requester, cardOwner string
	if err = p.store.db.QueryRowContext(call, q.HGSimBankNoticeSourceSQL, decision.ApprovalID).Scan(&requester, &cardOwner); err != nil {
		return err
	}
	approval := notification.HGNotice{Category: "wallet", Title: "MLC 银行卡审批已处理",
		Content: "请在 MLC 银行卡管理中查看审批结果。", TargetType: "sim_bank_approval", TargetID: decision.ApprovalID}
	if err = p.notices.HGDeliver(call, envelope.EventID, requester, approval); err != nil {
		return err
	}
	if cardOwner != "" {
		card := notification.HGNotice{Category: "wallet", Title: "MLC 银行卡账户已更新", Content: "请查看本人银行卡余额与流水。", TargetType: "sim_bank"}
		// 同一人操作自己的卡时使用独立事件派送键，仍由通知中心阻止重复。
		if err = p.notices.HGDeliver(call, envelope.EventID+"-card", cardOwner, card); err != nil {
			return err
		}
	}
	return p.store.hgTransact(call, func(tx *sql.Tx) error {
		_, err := hgSimClaimInbox(call, tx, hgSimProjectionConsumer, envelope.EventID)
		return err
	})
}
