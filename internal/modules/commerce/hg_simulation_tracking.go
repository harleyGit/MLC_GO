package commerce

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	"MLC_GO/internal/modules/trade"
	q "MLC_GO/internal/pkg/mysql/queries"
	"MLC_GO/internal/response/hgerrors"
)

var hgSimShipmentStates = [...]trade.HGTradeState{
	trade.HGSimCreated, trade.HGSimCarrierAccepted, trade.HGSimInTransit, trade.HGSimOutForDelivery, trade.HGSimDelivered,
}

type hgSimTrackingEvent struct {
	ID         string             `json:"eventId"`     // 稳定事件标识，用作已验签请求的永久防重放键。
	ShipmentID string             `json:"shipmentId"`  // 绑定此次运单代次；旧代次仅补记。
	Carrier    string             `json:"carrierCode"` // MLC_DEMO 或 MLC_MANUAL，必须与数据库一致。
	Waybill    string             `json:"waybillNo"`   // 数据库绑定的模拟运单号。
	State      trade.HGTradeState `json:"type"`        // 仅揽收、运输、派送、签收四种受信事件。
	OccurredAt time.Time          `json:"occurredAt"`  // 承运商业务发生时间，按 UTC 毫秒存储。
}

type hgSimTrackingView struct {
	ID         string             `json:"eventId"`    // 当前运单的稳定轨迹事件 ID。
	State      trade.HGTradeState `json:"type"`       // 已核验的物流阶段。
	OccurredAt time.Time          `json:"occurredAt"` // 源事件发生的 UTC 时间。
	ReceivedAt time.Time          `json:"receivedAt"` // MySQL 接收的 UTC 时间。
}

type hgSimShipmentView struct {
	ID          string             `json:"shipmentId"`            // 当前有效运单代次 ID。
	Carrier     string             `json:"carrierCode"`           // 模拟承运商。
	Waybill     string             `json:"waybillNo,omitempty"`   // 已分配的运单号；待预约结果时为空。
	State       trade.HGTradeState `json:"status"`                // 当前权威包裹阶段。
	Pickup      string             `json:"pickupStatus"`          // 预约独立状态；手工录单为 NONE。
	Failure     string             `json:"failureCode,omitempty"` // 最近预约失败原因；成功或未预约时为空。
	Point       string             `json:"pickupPoint,omitempty"` // 仅商家/运营可见的预约地址 ID 或旧版模拟仓库名称。
	WindowStart *time.Time         `json:"windowStart,omitempty"` // 预约开始 UTC 时间；手工录单为空。
	WindowEnd   *time.Time         `json:"windowEnd,omitempty"`   // 预约结束 UTC 时间；手工录单为空。
}

type hgSimLogisticsView struct {
	OrderID    string              `json:"orderId"`        // 已授权查询的订单 ID。
	Version    uint64              `json:"version,string"` // 读取订单时的权威版本。
	Shipment   *hgSimShipmentView  `json:"shipment"`       // 当前有效运单；未预约或撤销后为 null。
	Events     []hgSimTrackingView `json:"events"`         // 当前有效包裹轨迹，发生时间倒序。
	NextCursor string              `json:"nextCursor"`     // 绑定主体和有效运单号的有界游标。
}

// HGConfigureSimLogisticsKey 只装配隔离物流渠道密钥；无配置仍可由专用 IAM 模拟身份登记。
func (s *HGSimTradeStore) HGConfigureSimLogisticsKey(keyHex string) error {
	if keyHex == "" {
		return nil
	}
	key, err := hex.DecodeString(keyHex)
	if err != nil || len(key) != 32 || bytes.Equal(key, s.addressKey) || s.pin != nil && bytes.Equal(key, s.pin.pepper) {
		return errors.New("模拟物流回调要求独立的 32 字节签名密钥")
	}
	s.logisticsKey = key
	return nil
}

func (s *HGSimTradeStore) hgSimVerifyLogistics(raw []byte, timestamp, signature string, now time.Time) bool {
	seconds, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil || strconv.FormatInt(seconds, 10) != timestamp ||
		seconds < now.Unix()-300 || seconds > now.Unix()+300 {
		return false
	}
	signed := append([]byte("MLC_SIM_LOGISTICS_V1\n"+timestamp+"\n"), raw...)
	return hgVerifySimulated(s.logisticsKey, signed, signature)
}

func (s *HGSimTradeStore) hgSimRecordTracking(ctx context.Context, actor string, event hgSimTrackingEvent) error {
	stage := uint8(0)
	for i := 1; i < len(hgSimShipmentStates); i++ {
		if hgSimShipmentStates[i] == event.State {
			stage = uint8(i)
			break
		}
	}
	if actor == "" || !hgID(event.ID) || !hgID(event.ShipmentID) || !hgID(event.Waybill) || stage == 0 || event.OccurredAt.IsZero() {
		return hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	event.OccurredAt = event.OccurredAt.UTC().Truncate(time.Millisecond)
	hash := hgSimHash(event.ShipmentID, event.Carrier, event.Waybill, string(event.State), event.OccurredAt.Format(time.RFC3339Nano))
	item, err := hgSimReadShipment(ctx, s.db, event.ShipmentID)
	if err != nil {
		return err
	}
	return s.hgTransact(ctx, func(tx *sql.Tx) error {
		row, err := hgSimLockOrder(ctx, tx, "", item.order)
		if err != nil {
			return err
		}
		target, err := hgSimReadShipment(ctx, tx, item.id)
		if err != nil {
			return err
		}
		if target.order != row.OrderID || target.carrier != event.Carrier || target.waybill != event.Waybill || row.PaymentStatus != trade.HGSimPaid {
			return hgerrors.New(hgerrors.HGCommonNotFound)
		}
		var prior []byte
		err = tx.QueryRowContext(ctx, q.HGSimTrackingDigestSQL, item.id, event.ID).Scan(&prior)
		if err == nil {
			if !bytes.Equal(prior, hash[:]) {
				return hgerrors.New(hgerrors.HGCommonIdempotencyConflict)
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if event.OccurredAt.Before(target.createdAt.Truncate(time.Second)) || event.OccurredAt.After(row.ServerNow.Add(2*time.Minute)) {
			return hgerrors.New(hgerrors.HGCommonInvalidParam)
		}
		inactive := row.shipment != item.id || target.pickup == "CANCELLED"
		if _, err = tx.ExecContext(ctx, q.HGSimTrackingInsertSQL, item.id, event.ID, stage, event.OccurredAt, actor, hash[:], inactive); err != nil || inactive {
			return err
		}
		return s.hgSimApplyTracking(ctx, tx, row, target, stage, event.OccurredAt, actor, event.ID)
	})
}

func (s *HGSimTradeStore) hgSimApplyTracking(ctx context.Context, tx *sql.Tx, row hgSimOrderRow, item hgSimShipment,
	stage uint8, occurred time.Time, actor, event string) error {
	if stage <= item.stage || item.lastAt.Valid && occurred.Before(item.lastAt.Time) {
		return nil // 保留乱序历史；永不回退权威状态和时间。
	}
	if item.stage == 0 {
		if stage != 1 {
			return nil // 未得到可信揽收前，只持久化证据。
		}
		if row.Status != trade.HGSimPaid || row.FulfillmentStatus != trade.HGSimWaitPickup {
			return hgerrors.New(hgerrors.HGMallOrderStatusConflict)
		}
		if err := s.hgSimAdvanceShipment(ctx, tx, row, item, 1, occurred, actor, event); err != nil {
			return err
		}
		item.stage, item.acceptedAt = 1, sql.NullTime{Time: occurred, Valid: true}
		row.Status, row.FulfillmentStatus, row.Version = trade.HGSimShipping, trade.HGSimShipping, row.Version+1
		err := tx.QueryRowContext(ctx, q.HGSimTrackingAheadSQL, item.id, occurred).Scan(&stage, &occurred)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
	}
	return s.hgSimAdvanceShipment(ctx, tx, row, item, stage, occurred, actor, event)
}

func (s *HGSimTradeStore) hgSimAdvanceShipment(ctx context.Context, tx *sql.Tx, row hgSimOrderRow, item hgSimShipment,
	stage uint8, occurred time.Time, actor, event string) error {
	if !trade.HGSimCanTransition(trade.HGSimShipments, hgSimShipmentStates[item.stage], hgSimShipmentStates[stage]) {
		return hgerrors.New(hgerrors.HGMallOrderStatusConflict)
	}
	next, nextFulfillment, kind := row.Status, row.FulfillmentStatus, "shipment.tracked"
	var delivered sql.NullTime
	switch stage {
	case 1:
		next, nextFulfillment, kind = trade.HGSimShipping, trade.HGSimShipping, "shipment.accepted"
		item.acceptedAt = sql.NullTime{Time: occurred, Valid: true}
		if err := hgExactlyOne(tx.ExecContext(ctx, q.HGSimCommerceShippedSQL, item.carrier, item.waybill, occurred, row.OrderID)); err != nil {
			return err
		}
		if err := hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceShipTradeSQL, row.OrderID)); err != nil {
			return err
		}
	case 4:
		next, nextFulfillment, kind = trade.HGSimDelivered, trade.HGSimDelivered, "shipment.delivered"
		delivered = sql.NullTime{Time: occurred, Valid: true}
	}
	if err := hgExactlyOne(tx.ExecContext(ctx, q.HGSimShipmentStageSQL, stage, item.acceptedAt, occurred, item.id, item.stage)); err != nil {
		return err
	}
	if nextFulfillment != row.FulfillmentStatus {
		if !trade.HGSimCanTransition(trade.HGSimFulfillments, row.FulfillmentStatus, nextFulfillment) {
			return hgerrors.New(hgerrors.HGMallOrderStatusConflict)
		}
		if err := hgExactlyOne(tx.ExecContext(ctx, q.HGSimFulfillmentUpdateSQL, nextFulfillment, item.id, delivered,
			row.OrderID, row.FulfillmentStatus, item.id)); err != nil {
			return err
		}
		if delivered.Valid {
			if err := hgExactlyOne(tx.ExecContext(ctx, q.HGSimReceiptScheduleSQL, delivered.Time.Add(s.receiptAfter), row.OrderID)); err != nil {
				return err
			}
		}
	}
	return s.hgSimTouchOrder(ctx, tx, row, next, actor, event, kind)
}

func (s *HGSimTradeStore) hgSimLogistics(ctx context.Context, row hgSimOrderRow, scope, cursor string, merchant bool) (hgSimLogisticsView, error) {
	view := hgSimLogisticsView{OrderID: row.OrderID, Version: row.Version, Events: make([]hgSimTrackingView, 0, 50)}
	if row.shipment == "" {
		if cursor != "" {
			return view, hgerrors.New(hgerrors.HGCommonInvalidParam)
		}
		return view, nil
	}
	item, err := hgSimReadShipment(ctx, s.db, row.shipment)
	if err != nil {
		return view, err
	}
	if item.order != row.OrderID {
		return view, hgerrors.New(hgerrors.HGCommonUnavailable)
	}
	view.Shipment = &hgSimShipmentView{ID: item.id, Carrier: item.carrier, Waybill: item.waybill,
		State: hgSimShipmentStates[item.stage], Pickup: item.pickup, Failure: item.failure}
	if merchant {
		view.Shipment.Point = item.point
		if item.start.Valid {
			view.Shipment.WindowStart = &item.start.Time
		}
		if item.end.Valid {
			view.Shipment.WindowEnd = &item.end.Time
		}
	}
	scope += ":" + item.id
	stamp, before := time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC), ^uint64(0)
	if cursor != "" {
		value, err := s.hgSimCursorValue(scope, cursor)
		if err != nil {
			return view, err
		}
		stamp, before, err = hgSimTrackingCursor(value)
		if err != nil {
			return view, err
		}
	}
	rows, err := s.db.QueryContext(ctx, q.HGSimTrackingPageSQL, item.id, stamp, stamp, before, item.stage)
	if err != nil {
		return view, err
	}
	defer rows.Close()
	var previous uint64
	for rows.Next() {
		var id uint64
		var stage uint8
		var event hgSimTrackingView
		if err := rows.Scan(&id, &event.ID, &stage, &event.OccurredAt, &event.ReceivedAt); err != nil {
			return view, err
		}
		if len(view.Events) == 50 {
			timeKey := strconv.FormatInt(view.Events[49].OccurredAt.UnixMilli(), 10)
			view.NextCursor = s.hgSimSignedCursor(scope, timeKey+":"+strconv.FormatUint(previous, 10))
			break
		}
		event.State = hgSimShipmentStates[stage]
		view.Events = append(view.Events, event)
		previous = id
	}
	return view, rows.Err()
}

func hgSimTrackingCursor(value string) (time.Time, uint64, error) {
	millis, id, _ := strings.Cut(value, ":")
	stamp, stampErr := strconv.ParseInt(millis, 10, 64)
	before, idErr := strconv.ParseUint(id, 10, 64)
	if stampErr != nil || idErr != nil || stamp <= 0 || before == 0 {
		return time.Time{}, 0, hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	return time.UnixMilli(stamp).UTC(), before, nil
}
