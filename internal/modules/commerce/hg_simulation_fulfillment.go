package commerce

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"

	"MLC_GO/internal/modules/iam"
	"MLC_GO/internal/modules/trade"
	q "MLC_GO/internal/pkg/mysql/queries"
	permission "MLC_GO/internal/pkg/permission"
	util "MLC_GO/internal/pkg/utils"
	"MLC_GO/internal/response/hgerrors"

	"github.com/go-sql-driver/mysql"
)

const (
	hgSimDemoCarrier   = "MLC_DEMO"
	hgSimManualCarrier = "MLC_MANUAL"
)

type hgSimFulfillment struct {
	state      trade.HGTradeState // 当前独立履约状态；初始 WAIT_PACK。
	shipment   string             // 当前有效包裹 ID；无包裹为空。
	blocked    bool               // 该订单当前的售后发货门禁。
	deadline   time.Time          // 预计最迟发货时间，UTC 毫秒。
	delivered  sql.NullTime       // 权威签收业务时间，签收前为空。
	receiptDue sql.NullTime       // 自动确认可执行时间；签收前、确认后和冻结时为空。
}

type hgSimFulfillmentInput struct {
	ShopID          string    `json:"shopId"`                    // 请求选择店铺；服务端核对活动资格和所有权。
	OrderID         string    `json:"orderId"`                   // 已支付的本店虚拟卡订单。
	Version         uint64    `json:"version,string"`            // 操作基于的权威订单版本。
	RequestID       string    `json:"requestId"`                 // 原操作稳定 ID；与可选 Idempotency-Key 相同。
	ShipmentID      string    `json:"shipmentId,omitempty"`      // 取消时必须等于当前包裹 ID。
	Waybill         string    `json:"waybillNo,omitempty"`       // 手工录入的模拟单号，1–64 ASCII 字符。
	WindowStart     time.Time `json:"windowStart,omitempty"`     // 预约 UTC 开始时刻，精度毫秒。
	WindowEnd       time.Time `json:"windowEnd,omitempty"`       // 预约 UTC 结束时刻，精度毫秒。
	PickupAddressID string    `json:"pickupAddressId,omitempty"` // 预约时店主看见的默认地址 ID，空时兼容旧取件标签。
}

type hgSimFulfillmentResult struct {
	OrderID    string `json:"orderId"`              // 已持久化受理操作的订单。
	ShipmentID string `json:"shipmentId,omitempty"` // 原命令关联的包裹，打包无包裹时为空。
}

// hgSimRequireShop 延用现有已审核店主资格；全局角色和客户端 shopId 不授予其他店铺数据。
func hgSimRequireShop(ctx context.Context, db hgTemplateQuerier, actor, shop string) error {
	if actor == "" || !hgID(shop) {
		return hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	var owner string
	err := db.QueryRowContext(ctx, q.HGSimShopOwnerSQL, shop).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) || err == nil && owner != actor {
		return hgerrors.New(hgerrors.HGCommonForbidden)
	}
	return err
}

func hgSimLoadFulfillment(ctx context.Context, db hgTemplateQuerier, row hgSimOrderRow) (hgSimFulfillment, error) {
	var f hgSimFulfillment
	err := db.QueryRowContext(ctx, q.HGSimFulfillmentSQL, row.OrderID, row.ShopID).
		Scan(&f.state, &f.shipment, &f.blocked, &f.deadline, &f.delivered, &f.receiptDue)
	return f, err
}

func hgSimShopCanShip(ctx context.Context, authority *iam.HGService, actor, shop string) (bool, error) {
	decision, err := authority.Authorize(ctx, actor, string(permission.HGMallOrderShip),
		iam.HGResource{ScopeType: "shop", ScopeID: shop, OwnerID: actor, RequireOwner: true})
	return decision.Allowed, err
}

func hgSimMerchantView(row hgSimOrderRow, canShip bool) trade.HGSimOrderView {
	row.PaymentID = ""
	if canShip && row.Status == trade.HGSimPaid && !row.MembershipCard {
		if !row.refundBlocked {
			switch row.FulfillmentStatus {
			case trade.HGSimWaitPack:
				row.AllowedActions = append(row.AllowedActions, "pack")
			case trade.HGSimPacked:
				row.AllowedActions = append(row.AllowedActions, "pickup", "waybill")
			case trade.HGSimPickupFailed:
				row.AllowedActions = append(row.AllowedActions, "pickup")
			}
		}
		if row.shipment != "" {
			row.AllowedActions = append(row.AllowedActions, "cancelPickup")
		}
		if !row.refundBlocked {
			row.AllowedActions = append(row.AllowedActions, "receiver")
		}
	}
	return row.HGSimOrderView
}

func (s *HGSimTradeStore) hgSimMerchantOrder(ctx context.Context, actor, shop, id string) (hgSimOrderRow, error) {
	if !hgID(id) {
		return hgSimOrderRow{}, hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	if err := hgSimRequireShop(ctx, s.db, actor, shop); err != nil {
		return hgSimOrderRow{}, err
	}
	row, err := hgSimScanOrder(s.db.QueryRowContext(ctx, q.HGSimMerchantOrderSQL, id, shop))
	if errors.Is(err, sql.ErrNoRows) {
		err = hgerrors.New(hgerrors.HGMallOrderNotFound)
	}
	return row, err
}

func (s *HGSimTradeStore) hgSimMerchantOrders(ctx context.Context, authority *iam.HGService, actor, shop, status, cursor, id string) (hgSimOrderPage, error) {
	page := hgSimOrderPage{Items: make([]trade.HGSimOrderView, 0, 50)}
	if err := hgSimRequireShop(ctx, s.db, actor, shop); err != nil {
		return page, err
	}
	switch trade.HGTradeState(status) {
	case "", trade.HGSimWaitPack, trade.HGSimPacked, trade.HGSimPickupRequested, trade.HGSimWaitPickup,
		trade.HGSimPickupFailed, trade.HGSimShipping, trade.HGSimDelivered:
	default:
		return page, hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	canShip, err := hgSimShopCanShip(ctx, authority, actor, shop)
	if err != nil {
		return page, err
	}
	if id != "" {
		if cursor != "" {
			return page, hgerrors.New(hgerrors.HGCommonInvalidParam)
		}
		row, err := s.hgSimMerchantOrder(ctx, actor, shop, id)
		if hgerrors.Resolve(err).Code == hgerrors.HGMallOrderNotFound {
			return page, nil
		}
		if err == nil && (status == "" || string(row.FulfillmentStatus) == status) {
			page.Items = append(page.Items, hgSimMerchantView(row, canShip))
		}
		return page, err
	}
	scope := "shop:" + actor + ":" + shop + ":" + status
	upper := "~"
	if cursor != "" {
		upper, err = s.hgSimCursorValue(scope, cursor)
		if err != nil || !hgID(upper) {
			return page, hgerrors.New(hgerrors.HGCommonInvalidParam)
		}
	}
	rows, err := s.db.QueryContext(ctx, q.HGSimMerchantOrdersSQL, shop, upper, shop)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	var previous string
	for i := 0; rows.Next(); i++ {
		row, err := hgSimScanOrder(rows)
		if err != nil {
			return page, err
		}
		if i == 50 {
			page.NextCursor = s.hgSimSignedCursor(scope, previous)
			break
		}
		previous = row.OrderID
		if status == "" || string(row.FulfillmentStatus) == status {
			page.Items = append(page.Items, hgSimMerchantView(row, canShip))
		}
	}
	return page, rows.Err()
}

func (s *HGSimTradeStore) hgSimMerchantReceiver(ctx context.Context, actor, shop, id string) (hgSimAddress, error) {
	if !hgID(id) {
		return hgSimAddress{}, hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	var box []byte
	err := s.hgTransact(ctx, func(tx *sql.Tx) error {
		if err := hgSimRequireShop(ctx, tx, actor, shop); err != nil {
			return err
		}
		row, err := hgSimLockMerchantOrder(ctx, tx, shop, id)
		if err != nil {
			return err
		}
		if row.MembershipCard || row.Status != trade.HGSimPaid || row.refundBlocked {
			return hgerrors.New(hgerrors.HGMallOrderStatusConflict)
		}
		if err = tx.QueryRowContext(ctx, q.HGSimAddressBoxSQL, id, row.owner, row.owner).Scan(&box); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, q.HGSimMerchantAddressAuditSQL, id, shop, actor)
		return err
	})
	if err != nil {
		return hgSimAddress{}, err
	}
	return s.hgSimOpenAddress(id, box)
}

func hgSimLockMerchantOrder(ctx context.Context, tx *sql.Tx, shop, id string) (hgSimOrderRow, error) {
	var found string
	err := tx.QueryRowContext(ctx, q.HGSimMerchantOrderLockSQL, id, shop).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return hgSimOrderRow{}, hgerrors.New(hgerrors.HGMallOrderNotFound)
	}
	if err != nil {
		return hgSimOrderRow{}, err
	}
	row, err := hgSimOrderRowByID(ctx, tx, id)
	if err == nil && row.PaymentStatus != trade.HGSimPaid {
		err = hgerrors.New(hgerrors.HGMallOrderNotFound)
	}
	return row, err
}

// hgSimChangeFulfillment 更新本订单的唯一履约行，并在同事务记录权威版本和通知。
func (s *HGSimTradeStore) hgSimChangeFulfillment(ctx context.Context, tx *sql.Tx, row hgSimOrderRow, f hgSimFulfillment,
	next trade.HGTradeState, shipment, actor, request, kind string) error {
	if !trade.HGSimCanTransition(trade.HGSimFulfillments, f.state, next) {
		return hgerrors.New(hgerrors.HGMallOrderStatusConflict)
	}
	if err := hgExactlyOne(tx.ExecContext(ctx, q.HGSimFulfillmentUpdateSQL, next, shipment, f.delivered, row.OrderID, f.state, f.shipment)); err != nil {
		return err
	}
	return s.hgSimTouchOrder(ctx, tx, row, row.Status, actor, request, kind)
}

func (s *HGSimTradeStore) hgSimTouchOrder(ctx context.Context, tx *sql.Tx, row hgSimOrderRow, next trade.HGTradeState, actor, request, kind string) error {
	var err error
	if next == row.Status {
		err = hgExactlyOne(tx.ExecContext(ctx, q.HGSimAdvanceOrderVersionSQL, row.OrderID, row.Version))
	} else {
		if !trade.HGSimCanTransition(trade.HGSimOrders, row.Status, next) {
			return hgerrors.New(hgerrors.HGMallOrderStatusConflict)
		}
		reason := ""
		if next == trade.HGSimRefunded {
			reason = "REFUNDED"
		}
		err = hgExactlyOne(tx.ExecContext(ctx, q.HGSimOrderStateSQL, next, reason, row.OrderID, row.Version, row.Status))
	}
	if err != nil {
		return err
	}
	return s.hgRecordChange(ctx, tx, hgSimChange{order: row.OrderID, version: row.Version + 1, action: kind, actor: actor, request: request, from: row.Status, to: next})
}

func (s *HGSimTradeStore) hgSimFulfill(ctx context.Context, actor, action string, input hgSimFulfillmentInput) (hgSimFulfillmentResult, error) {
	result := hgSimFulfillmentResult{OrderID: input.OrderID}
	if !hgID(input.OrderID) || !hgID(input.RequestID) || input.Version == 0 {
		return result, hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	if input.PickupAddressID != "" && (action != "pickup" || !hgID(input.PickupAddressID)) {
		return result, hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	input.WindowStart = input.WindowStart.UTC().Truncate(time.Millisecond)
	input.WindowEnd = input.WindowEnd.UTC().Truncate(time.Millisecond)
	// 旧客户端沿用原幂等摘要；新预约绑定用户确认的地址，避免同一请求键更换取件点。
	hgCommandFields := []string{input.ShopID, input.OrderID, strconv.FormatUint(input.Version, 10), input.ShipmentID, input.Waybill,
		input.WindowStart.Format(time.RFC3339Nano), input.WindowEnd.Format(time.RFC3339Nano)}
	if input.PickupAddressID != "" {
		hgCommandFields = append(hgCommandFields, input.PickupAddressID)
	}
	cmd := hgSimCommand{actor: actor, operation: "fulfill_" + action, key: input.RequestID, hash: hgSimHash(hgCommandFields...)}
	err := s.hgTransact(ctx, func(tx *sql.Tx) error {
		if err := hgSimRequireShop(ctx, tx, actor, input.ShopID); err != nil {
			return err
		}
		row, err := hgSimLockMerchantOrder(ctx, tx, input.ShopID, input.OrderID)
		if err != nil {
			return err
		}
		saved, found, err := hgSimReplayCommand(ctx, tx, cmd)
		if err != nil {
			return err
		}
		if found {
			result.ShipmentID = ""
			if saved != row.OrderID {
				result.ShipmentID = saved
			}
			return nil
		}
		if row.MembershipCard || row.Status != trade.HGSimPaid || row.Version != input.Version {
			return hgerrors.New(hgerrors.HGMallOrderStatusConflict)
		}
		f, err := hgSimLoadFulfillment(ctx, tx, row)
		if err != nil {
			return err
		}
		if f.blocked && action != "cancel" {
			return hgerrors.New(hgerrors.HGMallAfterSaleBlocked)
		}
		next, shipment, err := s.hgSimFulfillAction(ctx, tx, row, f, actor, action, input)
		if err != nil {
			return err
		}
		active := shipment
		if action == "cancel" {
			active = ""
		}
		if err = s.hgSimChangeFulfillment(ctx, tx, row, f, next, active, actor, input.RequestID, "fulfillment."+action); err != nil {
			return err
		}
		result.ShipmentID, saved = shipment, shipment
		if saved == "" {
			saved = row.OrderID
		}
		return hgSimSaveCommand(ctx, tx, cmd, saved)
	})
	return result, err
}

func (s *HGSimTradeStore) hgSimFulfillAction(ctx context.Context, tx *sql.Tx, row hgSimOrderRow, f hgSimFulfillment, actor, action string,
	input hgSimFulfillmentInput) (trade.HGTradeState, string, error) {
	switch action {
	case "pack":
		return trade.HGSimPacked, "", nil
	case "cancel":
		if f.shipment == "" || f.shipment != input.ShipmentID {
			return "", "", hgerrors.New(hgerrors.HGMallOrderStatusConflict)
		}
		return trade.HGSimPacked, f.shipment, hgExactlyOne(tx.ExecContext(ctx, q.HGSimShipmentCancelSQL, f.shipment, row.OrderID))
	case "pickup", "waybill":
		return hgSimCreateShipment(ctx, tx, row, f, actor, action, input)
	default:
		return "", "", hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
}

func hgSimCreateShipment(ctx context.Context, tx *sql.Tx, row hgSimOrderRow, f hgSimFulfillment, actor, action string,
	input hgSimFulfillmentInput) (trade.HGTradeState, string, error) {
	next, carrier, pickup := trade.HGSimWaitPickup, hgSimManualCarrier, "NONE"
	var waybill sql.NullString
	var windowStart, windowEnd, due sql.NullTime
	var point string
	if action == "pickup" {
		next, carrier, pickup = trade.HGSimPickupRequested, hgSimDemoCarrier, "REQUESTED"
		if input.WindowStart.Before(row.ServerNow) || !input.WindowEnd.After(input.WindowStart) ||
			input.WindowEnd.After(row.ServerNow.Add(7*24*time.Hour)) || input.WindowEnd.Sub(input.WindowStart) > 8*time.Hour {
			return "", "", hgerrors.New(hgerrors.HGCommonInvalidParam)
		}
		// 新预约只保存默认地址标识，模拟物流和商家轨迹无需收件人、电话或门牌原文。
		hgPickupQuery := q.HGSimPickupPointSQL
		hgPickupArgs := []any{row.ShopID}
		if input.PickupAddressID != "" {
			hgPickupQuery = q.HGSimDefaultPickupAddressSQL
			hgPickupArgs = []any{input.PickupAddressID, actor, actor}
		}
		err := tx.QueryRowContext(ctx, hgPickupQuery, hgPickupArgs...).Scan(&point)
		if errors.Is(err, sql.ErrNoRows) {
			err = hgerrors.New(hgerrors.HGMallAddressRequired)
		}
		if err != nil {
			return "", "", err
		}
		windowStart, windowEnd, due = sql.NullTime{Time: input.WindowStart, Valid: true}, sql.NullTime{Time: input.WindowEnd, Valid: true}, sql.NullTime{Time: row.ServerNow, Valid: true}
	} else {
		if !hgID(input.Waybill) {
			return "", "", hgerrors.New(hgerrors.HGCommonInvalidParam)
		}
		waybill = sql.NullString{String: strings.ToUpper(input.Waybill), Valid: true}
	}
	if !trade.HGSimCanTransition(trade.HGSimFulfillments, f.state, next) {
		return "", "", hgerrors.New(hgerrors.HGMallOrderStatusConflict)
	}
	id := util.GenerateBusinessID("SIMSHIP")
	_, err := tx.ExecContext(ctx, q.HGSimShipmentInsertSQL, id, row.OrderID, carrier, waybill, point, windowStart, windowEnd, pickup, due)
	var dbErr *mysql.MySQLError
	if errors.As(err, &dbErr) && dbErr.Number == 1062 {
		return "", "", hgerrors.New(hgerrors.HGCommonIdempotencyConflict)
	}
	return next, id, err
}
