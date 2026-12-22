package commerce

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"MLC_GO/internal/modules/trade"
	q "MLC_GO/internal/pkg/mysql/queries"
	"MLC_GO/internal/response/hgerrors"
)

type hgSimShipment struct {
	id         string       // 服务器生成的包裹代次，亦为模拟预约幂等键。
	order      string       // 对应虚拟卡订单 ID。
	carrier    string       // MLC_DEMO 或 MLC_MANUAL；不连真实承运商。
	waybill    string       // 与代次永久绑定的运单号，未生成时为空。
	point      string       // 预约保存的模拟仓库名称，手工录单为空。
	start      sql.NullTime // 预约开始时间（UTC 毫秒）；手工录单为空。
	end        sql.NullTime // 预约结束时间（UTC 毫秒）；手工录单为空。
	pickup     string       // NONE、REQUESTED、CONFIRMED、FAILED 或 CANCELLED。
	lease      uint64       // 认领代次，阻止失去租约的结果提交。
	failure    string       // 可供商家处理的预约失败原因；无失败为空。
	stage      uint8        // 0–4 依次为创建、揽收、运输、派送、签收。
	acceptedAt sql.NullTime // 已信任的揽收业务时间，UTC 毫秒。
	lastAt     sql.NullTime // 最新推进状态的可信事件时间，UTC 毫秒。
	createdAt  time.Time    // 包裹生成的数据库 UTC 毫秒。
}

func hgSimReadShipment(ctx context.Context, db hgTemplateQuerier, id string) (hgSimShipment, error) {
	item := hgSimShipment{id: id}
	err := db.QueryRowContext(ctx, q.HGSimShipmentReadSQL, id).Scan(&item.order, &item.carrier, &item.waybill, &item.point,
		&item.start, &item.end, &item.pickup, &item.lease, &item.failure, &item.stage, &item.acceptedAt, &item.lastAt, &item.createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = hgerrors.New(hgerrors.HGCommonNotFound)
	}
	return item, err
}

// hgSimPickupAdapter 只为隔离包裹分配可重放的模拟单号；调用必须在数据库事务外。
type hgSimPickupAdapter interface {
	hgBook(context.Context, hgSimShipment) (string, error)
}

type hgSimDemoPickup struct{}

func (hgSimDemoPickup) hgBook(ctx context.Context, item hgSimShipment) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if item.carrier != hgSimDemoCarrier || item.point == "" || !item.start.Valid || !item.end.Valid {
		return "", errors.New("模拟预约缺少有效取件点或时段")
	}
	return "DEMO-" + item.id, nil
}

// HGStartSimPickupWorker 仅在独立模拟装配后领取已受理的预约，维护模式继续处理。
func HGStartSimPickupWorker(store *HGSimTradeStore) *HGExpiryWorker {
	if store == nil {
		return nil
	}
	return hgStartCommerceBatch(store.hgSimPickupBatch, 2*time.Second, "模拟物流预约")
}

func (s *HGSimTradeStore) hgSimPickupBatch(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, q.HGSimDuePickupSQL)
	if err != nil {
		return err
	}
	ids := make([]string, 0, 12)
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	var result error
	for _, id := range ids {
		if err = ctx.Err(); err != nil {
			return errors.Join(result, err)
		}
		result = errors.Join(result, s.hgSimRunPickup(ctx, id))
	}
	return result
}

func (s *HGSimTradeStore) hgSimRunPickup(ctx context.Context, id string) error {
	item, err := hgSimReadShipment(ctx, s.db, id)
	if err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, q.HGSimPickupClaimSQL, id, item.lease)
	if err != nil {
		return err
	}
	claimed, err := result.RowsAffected()
	if err != nil || claimed == 0 {
		return err
	}
	item.lease++
	call, cancel := context.WithTimeout(ctx, time.Second)
	waybill, bookErr := s.pickup.hgBook(call, item)
	if bookErr == nil {
		bookErr = call.Err()
	}
	cancel()
	// 故障或超时没有外部副作用；只在数据库仍认领本代次时记录失败，重约由新命令触发。
	return s.hgSimFinishPickup(ctx, item, waybill, bookErr)
}

func (s *HGSimTradeStore) hgSimFinishPickup(ctx context.Context, item hgSimShipment, waybill string, bookErr error) error {
	return s.hgTransact(ctx, func(tx *sql.Tx) error {
		row, err := hgSimLockOrder(ctx, tx, "", item.order)
		if err != nil {
			return err
		}
		f, err := hgSimLoadFulfillment(ctx, tx, row)
		if err != nil {
			return err
		}
		if f.shipment != item.id || f.state != trade.HGSimPickupRequested || row.Status != trade.HGSimPaid {
			return nil
		}
		pickup, failure, next := "CONFIRMED", "", trade.HGSimWaitPickup
		if f.blocked {
			failure = "AFTER_SALE"
		} else if !item.end.Valid || !item.end.Time.After(row.ServerNow) {
			failure = "WINDOW_EXPIRED"
		} else if bookErr != nil || !hgID(waybill) {
			failure = "PROVIDER_UNAVAILABLE"
		}
		number := sql.NullString{String: waybill, Valid: failure == ""}
		if failure != "" {
			pickup, next = "FAILED", trade.HGSimPickupFailed
		}
		res, err := tx.ExecContext(ctx, q.HGSimPickupResultSQL, pickup, number, failure, item.id, item.lease)
		if err != nil {
			return err
		}
		updated, err := res.RowsAffected()
		if err != nil || updated == 0 {
			return err // 已换代或被其他工作者认领。
		}
		return s.hgSimChangeFulfillment(ctx, tx, row, f, next, item.id, "system:pickup", item.id, "fulfillment.pickup_result")
	})
}
