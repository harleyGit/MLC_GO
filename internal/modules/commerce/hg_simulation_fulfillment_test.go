package commerce

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"net"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"MLC_GO/internal/modules/trade"
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"MLC_GO/internal/response/hgerrors"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/semaphore"
)

func TestHGSimLogisticsSignature(t *testing.T) {
	store := &HGSimTradeStore{}
	key := bytes.Repeat([]byte{15}, 32)
	if err := store.HGConfigureSimLogisticsKey(hex.EncodeToString(key)); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1797955200, 0)
	stamp := strconv.FormatInt(now.Unix(), 10)
	body := []byte(`{"shipmentId":"SIM-TEST","type":"CARRIER_ACCEPTED"}`)
	signature := HGSimulatedSignature(key, append([]byte("MLC_SIM_LOGISTICS_V1\n"+stamp+"\n"), body...))
	if !store.hgSimVerifyLogistics(body, stamp, signature, now) {
		t.Fatal("拒绝有效独立渠道签名")
	}
	if store.hgSimVerifyLogistics(body, stamp, signature, now.Add(301*time.Second)) ||
		store.hgSimVerifyLogistics(append(body, ' '), stamp, signature, now) ||
		store.hgSimVerifyLogistics(body, strconv.FormatInt(now.Unix()+1, 10), signature, now) {
		t.Fatal("过期或绑定内容变化的签名不能通过验证")
	}
}

type hgSimPickupTestAdapter func(context.Context, hgSimShipment) (string, error)

func (adapter hgSimPickupTestAdapter) hgBook(ctx context.Context, item hgSimShipment) (string, error) {
	return adapter(ctx, item)
}

func TestHGSimPickupUsesConfirmedDefaultAddress(t *testing.T) {
	for _, hgDefaultExists := range []bool{false, true} {
		t.Run(strconv.FormatBool(hgDefaultExists), func(t *testing.T) {
			hgDB, hgMock, hgErr := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
			if hgErr != nil {
				t.Fatal(hgErr)
			}
			defer hgDB.Close()
			hgNow := time.Now().UTC()
			hgOrder := hgSimOrderRow{HGSimOrderView: trade.HGSimOrderView{OrderID: "SIMORDER_1", ShopID: "SHOP_1", ServerNow: hgNow}}
			hgInput := hgSimFulfillmentInput{PickupAddressID: "ADDR_TEST", WindowStart: hgNow.Add(time.Hour), WindowEnd: hgNow.Add(2 * time.Hour)}
			hgMock.ExpectBegin()
			hgAddressRows := sqlmock.NewRows([]string{"address_id"})
			if hgDefaultExists {
				hgAddressRows.AddRow(hgInput.PickupAddressID)
			}
			hgMock.ExpectQuery(q.HGSimDefaultPickupAddressSQL).WithArgs(hgInput.PickupAddressID, "SELLER_1", "SELLER_1").WillReturnRows(hgAddressRows)
			if hgDefaultExists {
				hgMock.ExpectExec(q.HGSimShipmentInsertSQL).
					WithArgs(sqlmock.AnyArg(), hgOrder.OrderID, hgSimDemoCarrier, nil, hgInput.PickupAddressID, hgInput.WindowStart, hgInput.WindowEnd, "REQUESTED", hgNow).
					WillReturnResult(sqlmock.NewResult(1, 1))
			}
			hgMock.ExpectRollback()
			hgTx, hgErr := hgDB.Begin()
			if hgErr != nil {
				t.Fatal(hgErr)
			}
			hgNext, hgShipment, hgErr := hgSimCreateShipment(t.Context(), hgTx, hgOrder, hgSimFulfillment{state: trade.HGSimPacked}, "SELLER_1", "pickup", hgInput)
			if hgRollback := hgTx.Rollback(); hgRollback != nil {
				t.Fatal(hgRollback)
			}
			if hgDefaultExists {
				if hgErr != nil || hgNext != trade.HGSimPickupRequested || hgShipment == "" {
					t.Fatalf("默认地址未生成预约：%v", hgErr)
				}
			} else if hgErr == nil || hgerrors.Resolve(hgErr).Code != hgerrors.HGMallAddressRequired {
				t.Fatalf("缺少本人默认地址时应拒绝预约：%v", hgErr)
			}
			if hgErr = hgMock.ExpectationsWereMet(); hgErr != nil {
				t.Fatal(hgErr)
			}
		})
	}
}

func TestHGSimFulfillmentAndTrackingMySQL(t *testing.T) {
	db, ctx := hgSimTestDB(t, hgSimSchemaVersion)
	address := os.Getenv("MLC_COMMERCE_TEST_REDIS_ADDR")
	host, port, err := net.SplitHostPort(address)
	if err != nil || host != "127.0.0.1" || port == "" || port == "6379" {
		t.Skip("履约验收要求隔离 Redis 付款")
	}
	client := redis.NewClient(&redis.Options{Addr: address, DB: 9})
	t.Cleanup(func() { _ = client.Close() })
	store := hgSimTestStore(t, db, ctx)
	store.pin = &hgSimPINSecurity{pepper: bytes.Repeat([]byte{8}, 32), redis: client, limit: semaphore.NewWeighted(4)}
	product, sku, shop, seller := hgSimFixtureCatalog(t, ctx, db, 2)
	_, _, otherShop, otherSeller := hgSimFixtureCatalog(t, ctx, db, 1)
	buyer := hgSimFixtureBuyer(t, ctx, db)
	order := hgSimFixtureOrder(t, ctx, store, buyer, product, sku)
	cmd := func() hgSimFulfillmentInput {
		t.Helper()
		current, err := store.HGSimOrder(ctx, buyer, order.OrderID)
		if err != nil {
			t.Fatal(err)
		}
		return hgSimFulfillmentInput{ShopID: shop, OrderID: current.OrderID, Version: current.Version, RequestID: util.GenerateBusinessID("SIMFULREQ")}
	}
	requireCode := func(err error, code hgerrors.Code) {
		t.Helper()
		if err == nil || hgerrors.Resolve(err).Code != code {
			t.Fatalf("预期业务码 %v，实际 %v", code, err)
		}
	}
	_, err = store.hgSimFulfill(ctx, seller, "pack", cmd())
	requireCode(err, hgerrors.HGMallOrderNotFound)
	hgSimPayFixtureOrder(t, ctx, store, buyer, order)
	if err = store.shopIAM.EnsureMerchant(ctx, seller, shop); err != nil {
		t.Fatal(err)
	}
	paid, err := store.hgSimMerchantOrders(ctx, store.shopIAM, seller, shop, "WAIT_PACK", "", "")
	if err != nil || len(paid.Items) != 1 || paid.Items[0].PaymentID != "" || !slices.Contains(paid.Items[0].AllowedActions, "pack") {
		t.Fatalf("付款后工作台未读取对应履约动作：数量=%d %v", len(paid.Items), err)
	}
	_, err = store.hgSimMerchantOrder(ctx, otherSeller, otherShop, order.OrderID)
	requireCode(err, hgerrors.HGMallOrderNotFound)
	_, err = store.hgSimFulfill(ctx, otherSeller, "pack", cmd())
	requireCode(err, hgerrors.HGCommonForbidden)
	if address, err := store.hgSimMerchantReceiver(ctx, seller, shop, order.OrderID); err != nil || address.Detail == "" {
		t.Fatalf("有效履约期无法审计解封：%v", err)
	}
	pack := cmd()
	if _, err = store.hgSimFulfill(ctx, seller, "pack", pack); err != nil {
		t.Fatal(err)
	}
	if _, err = store.hgSimFulfill(ctx, seller, "pack", pack); err != nil {
		t.Fatalf("原打包命令重放失败：%v", err)
	}
	if _, err = db.ExecContext(ctx, q.HGSimSavePickupPointSQL, shop, "测试仓库"); err != nil {
		t.Fatal(err)
	}
	pickup := func() hgSimFulfillmentInput {
		input := cmd()
		input.WindowStart, input.WindowEnd = time.Now().Add(time.Hour), time.Now().Add(2*time.Hour)
		return input
	}
	pickupResult := func(input hgSimFulfillmentInput) hgSimFulfillmentResult {
		t.Helper()
		result, err := store.hgSimFulfill(ctx, seller, "pickup", input)
		if err != nil || result.ShipmentID == "" {
			t.Fatalf("模拟预约未持久化：%v", err)
		}
		return result
	}
	first := pickup()
	failed := pickupResult(first)
	if duplicate := pickupResult(first); duplicate != failed {
		t.Fatal("同一预约命令生成了多个运单")
	}
	store.pickup = hgSimPickupTestAdapter(func(ctx context.Context, _ hgSimShipment) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	})
	if err = store.hgSimPickupBatch(ctx); err != nil {
		t.Fatal(err)
	}
	if item, err := hgSimReadShipment(ctx, db, failed.ShipmentID); err != nil || item.pickup != "FAILED" || item.failure != "PROVIDER_UNAVAILABLE" || item.waybill != "" {
		t.Fatalf("超时的预约不得生单：%v", err)
	}
	store.pickup = hgSimDemoPickup{}
	// 新预约只接受店主自己的默认地址，旧版取件标签不能替代指定地址。
	hgSellerAddress := hgSimFixtureAddress(t, ctx, db, seller)
	hgPickup := pickup()
	hgPickup.PickupAddressID = hgSellerAddress
	_, err = store.hgSimFulfill(ctx, seller, "pickup", hgPickup)
	requireCode(err, hgerrors.HGMallAddressRequired)
	hgOtherAddress := hgSimFixtureAddress(t, ctx, db, otherSeller)
	hgSimExecFixture(t, ctx, db, q.HGAddressPromoteSQL, otherSeller)
	hgOtherPickup := pickup()
	hgOtherPickup.PickupAddressID = hgOtherAddress
	_, err = store.hgSimFulfill(ctx, seller, "pickup", hgOtherPickup)
	requireCode(err, hgerrors.HGMallAddressRequired)
	hgSimExecFixture(t, ctx, db, q.HGAddressPromoteSQL, seller)
	active := pickupResult(hgPickup)
	if hgShipment, hgErr := hgSimReadShipment(ctx, db, active.ShipmentID); hgErr != nil || hgShipment.point != hgSellerAddress {
		t.Fatalf("预约未保存默认取件地址标识：%v", hgErr)
	}
	workers := make(chan error, 2)
	for range 2 {
		go func() { workers <- store.hgSimRunPickup(ctx, active.ShipmentID) }()
	}
	for range 2 {
		if err = <-workers; err != nil {
			t.Fatal(err)
		}
	}
	item, err := hgSimReadShipment(ctx, db, active.ShipmentID)
	if err != nil || item.pickup != "CONFIRMED" || item.lease != 1 || item.stage != 0 || item.waybill == "" {
		t.Fatalf("预约代次非唯一或被误置为已揽收：%v", err)
	}
	cancel := cmd()
	cancel.ShipmentID = item.id
	if _, err = store.hgSimFulfill(ctx, seller, "cancel", cancel); err != nil {
		t.Fatal(err)
	}
	old := hgSimTrackingEvent{ID: util.GenerateBusinessID("SIMTRACK"), ShipmentID: item.id, Carrier: item.carrier, Waybill: item.waybill,
		State: trade.HGSimCarrierAccepted, OccurredAt: time.Now()}
	if err = store.hgSimRecordTracking(ctx, "carrier:fixture", old); err != nil {
		t.Fatal(err)
	}
	manual := cmd()
	manual.Waybill = util.GenerateBusinessID("TESTWAYBILL")
	replacement, err := store.hgSimFulfill(ctx, seller, "waybill", manual)
	if err != nil || replacement.ShipmentID == active.ShipmentID {
		t.Fatalf("手工替换未得到新代次：%v", err)
	}
	cancel = cmd()
	cancel.ShipmentID = replacement.ShipmentID
	if _, err = store.hgSimFulfill(ctx, seller, "cancel", cancel); err != nil {
		t.Fatal(err)
	}
	reused := cmd()
	reused.Waybill = manual.Waybill
	_, err = store.hgSimFulfill(ctx, seller, "waybill", reused)
	requireCode(err, hgerrors.HGCommonIdempotencyConflict)
	reused.RequestID = util.GenerateBusinessID("SIMFULREQ")
	reused.Waybill = util.GenerateBusinessID("TESTWAYBILL")
	replacement, err = store.hgSimFulfill(ctx, seller, "waybill", reused)
	if err != nil {
		t.Fatal(err)
	}
	newItem, err := hgSimReadShipment(ctx, db, replacement.ShipmentID)
	if err != nil {
		t.Fatal(err)
	}
	record := func(state trade.HGTradeState, delay time.Duration) hgSimTrackingEvent {
		t.Helper()
		event := hgSimTrackingEvent{ID: util.GenerateBusinessID("SIMTRACK"), ShipmentID: newItem.id, Carrier: newItem.carrier, Waybill: newItem.waybill,
			State: state, OccurredAt: newItem.createdAt.Add(delay)}
		if err := store.hgSimRecordTracking(ctx, "carrier:fixture", event); err != nil {
			t.Fatal(err)
		}
		return event
	}
	check := func(state trade.HGTradeState) trade.HGSimOrderView {
		t.Helper()
		view, err := store.HGSimOrder(ctx, buyer, order.OrderID)
		if err != nil || view.Status != state {
			t.Fatalf("状态不符：应为 %s，实际 %s %v", state, view.Status, err)
		}
		return view
	}
	before := check(trade.HGSimPaid)
	record(trade.HGSimOutForDelivery, 2*time.Second)
	buffered := check(trade.HGSimPaid)
	if buffered.Version != before.Version {
		t.Fatal("提前到达的派送事件不能越过揽收")
	}
	record(trade.HGSimCarrierAccepted, 0)
	check(trade.HGSimShipping)
	record(trade.HGSimInTransit, time.Second)
	deliveredEvent := record(trade.HGSimDelivered, 3*time.Second)
	delivered := check(trade.HGSimDelivered)
	if err = store.hgSimRecordTracking(ctx, "carrier:fixture", deliveredEvent); err != nil || check(trade.HGSimDelivered).Version != delivered.Version {
		t.Fatalf("同事件被重复应用：%v", err)
	}
	deliveredEvent.State = trade.HGSimOutForDelivery
	requireCode(store.hgSimRecordTracking(ctx, "carrier:fixture", deliveredEvent), hgerrors.HGCommonIdempotencyConflict)
	_, err = store.hgSimMerchantReceiver(ctx, seller, shop, order.OrderID)
	requireCode(err, hgerrors.HGMallOrderStatusConflict)
	row, err := store.hgSimMerchantOrder(ctx, seller, shop, order.OrderID)
	if err != nil {
		t.Fatal(err)
	}
	logistics, err := store.hgSimLogistics(ctx, row, "shop:"+shop, "", true)
	if err != nil || logistics.Shipment == nil || logistics.Shipment.State != trade.HGSimDelivered ||
		len(logistics.Events) != 4 || logistics.Events[0].State != trade.HGSimDelivered || logistics.Events[3].State != trade.HGSimCarrierAccepted {
		t.Fatalf("有效运单轨迹不完整或顺序不正确：%v", err)
	}
}

func hgSimPayFixtureOrder(t *testing.T, ctx context.Context, store *HGSimTradeStore, buyer string, order trade.HGSimOrderView) {
	t.Helper()
	card, err := store.HGActivateSimCard(ctx, buyer)
	if err != nil {
		t.Fatal(err)
	}
	const pin = "314159" // 仅用于隔离测试主体。
	salt, digest, err := store.pin.hgNewHash(pin)
	if err == nil {
		err = store.hgTransact(ctx, func(tx *sql.Tx) error { return hgSimStorePIN(ctx, tx, buyer, salt, digest, false) })
	}
	if err != nil {
		t.Fatal(err)
	}
	actor := hgSimActor{user: buyer, session: util.GenerateBusinessID("SIMSESSION")}
	challenge, err := store.hgCreateSimChallenge(ctx, actor, hgSimChallengeInput{PaymentID: order.PaymentID, CardID: card.ID})
	if err != nil {
		t.Fatal(err)
	}
	view, err := store.hgConfirmSimPayment(ctx, actor, hgSimConfirmInput{PaymentID: order.PaymentID, CardID: card.ID,
		ChallengeID: challenge.ID, AttemptID: util.GenerateBusinessID("SIMATTEMPT"), PIN: pin})
	if err != nil || view.Status != trade.HGSimPaid {
		t.Fatalf("隔离订单未实际扣款：%v", err)
	}
}
