package commerce

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"sync"
	"testing"
	"time"

	"MLC_GO/internal/events"
	hgevent "MLC_GO/internal/events/membership"
	"MLC_GO/internal/modules/iam"
	memberrepo "MLC_GO/internal/modules/membership/repository"
	"MLC_GO/internal/modules/trade"
	"MLC_GO/internal/outbox"
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/semaphore"
)

func hgSimOrderMust(t *testing.T, ctx context.Context, store *HGSimTradeStore, buyer, orderID string) trade.HGSimOrderView {
	t.Helper()
	view, err := store.HGSimOrder(ctx, buyer, orderID)
	if err != nil {
		t.Fatal(err)
	}
	return view
}

// TestHGSimMembershipOrderGrowthMySQL 只在专用隔离进程中验证真实支付、收货、并发退款、事件重放与对账。
func TestHGSimMembershipOrderGrowthMySQL(t *testing.T) {
	if testing.Short() {
		t.Skip("隔离会员订单集成验收")
	}
	if os.Getenv("MLC_COMMERCE_TEST_CONFIG_DIR") == "" || os.Getenv("MLC_COMMERCE_INTEGRATION") != "1" ||
		os.Getenv("MLC_MEMBERSHIP_TEST_SOCKET") == "" ||
		os.Getenv("MLC_TRADE_SIMULATION_ID") != "mlc-membership-p04-isolated" {
		t.Skip("未指定专用会员订单隔离环境")
	}
	t.Setenv("MLC_MEMBERSHIP_ENABLED", "true")
	db, initial := hgSimTestDB(t, 135)
	ctx, stop := context.WithTimeout(initial, 120*time.Second)
	defer stop()
	store := hgSimTestStore(t, db, ctx)
	if err := store.HGConfigureSimLogisticsKey("6363636363636363636363636363636363636363636363636363636363636363"); err != nil {
		t.Fatal(err)
	}
	topic := "mlc-membership-p04"
	store.outbox = outbox.NewRepository(db, topic)
	if err := store.HGConfigureMembershipGrowth(true, topic); err != nil {
		t.Fatal(err)
	}
	redisClient := redis.NewClient(&redis.Options{Addr: os.Getenv("MLC_COMMERCE_TEST_REDIS_ADDR"), DB: 9})
	t.Cleanup(func() { _ = redisClient.Close() })
	store.pin = &hgSimPINSecurity{pepper: bytes.Repeat([]byte{8}, 32), redis: redisClient, limit: semaphore.NewWeighted(4)}
	store.shopIAM = iam.NewHGService(iam.NewHGRepository(db))
	repo := memberrepo.HGNewRepository(db, topic)
	zone := time.FixedZone("Asia/Shanghai", 8*3600)
	product, sku, shop, seller := hgSimFixtureCatalog(t, ctx, db, 10)
	buyer := hgSimFixtureBuyer(t, ctx, db)
	hgSimExecFixture(t, ctx, db, q.HGMembershipFixtureSKUPriceSQL, 25000, sku)
	order := hgSimFixtureOrder(t, ctx, store, buyer, product, sku)
	hgSimPayFixtureOrder(t, ctx, store, buyer, order)
	cmd := func() hgSimFulfillmentInput {
		view := hgSimOrderMust(t, ctx, store, buyer, order.OrderID)
		return hgSimFulfillmentInput{ShopID: shop, OrderID: order.OrderID, Version: view.Version, RequestID: util.GenerateBusinessID("SIMFULREQ")}
	}
	if _, err := store.hgSimFulfill(ctx, seller, "pack", cmd()); err != nil {
		t.Fatal(err)
	}
	hgSimExecFixture(t, ctx, db, q.HGSimSavePickupPointSQL, shop, "测试仓库")
	sellerAddress := hgSimFixtureAddress(t, ctx, db, seller)
	hgSimExecFixture(t, ctx, db, q.HGAddressPromoteSQL, seller)
	pickup := cmd()
	pickup.PickupAddressID, pickup.WindowStart, pickup.WindowEnd = sellerAddress, time.Now().Add(time.Hour), time.Now().Add(2*time.Hour)
	picked, err := store.hgSimFulfill(ctx, seller, "pickup", pickup)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.hgSimRunPickup(ctx, picked.ShipmentID); err != nil {
		t.Fatal(err)
	}
	item, err := hgSimReadShipment(ctx, db, picked.ShipmentID)
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []trade.HGTradeState{trade.HGSimCarrierAccepted, trade.HGSimInTransit, trade.HGSimDelivered} {
		if err := store.hgSimRecordTracking(ctx, "carrier:fixture", hgSimTrackingEvent{ID: util.GenerateBusinessID("SIMTRACK"),
			ShipmentID: item.id, Carrier: item.carrier, Waybill: item.waybill, State: state, OccurredAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.hgSimConfirmReceipt(ctx, buyer, order.OrderID, hgSimOrderMust(t, ctx, store, buyer, order.OrderID).Version, false); err != nil {
		t.Fatal(err)
	}
	completed := hgSimOrderMust(t, ctx, store, buyer, order.OrderID)
	profile, err := repo.HGProfile(ctx, buyer)
	if err != nil || profile.Experience != uint64(completed.AmountMinor/1000) || profile.Experience == 0 {
		t.Fatalf("确认收货未入账订单成长：订单=%+v 档案=%+v err=%v", completed, profile, err)
	}
	sale, err := store.hgSimRequestAfterSale(ctx, buyer, hgSimSaleInput{OrderID: order.OrderID, RequestID: util.GenerateBusinessID("CAPSALE"), Quantity: 1, Reason: "退款补偿验收"})
	if err != nil {
		t.Fatal(err)
	}
	if sale, err = store.hgSimReviewAfterSale(ctx, seller, hgSimSaleReviewInput{ShopID: shop, SaleID: sale.ID, RequestID: util.GenerateBusinessID("CAPREVIEW"), Version: sale.Version, Decision: "approve"}); err != nil {
		t.Fatal(err)
	}
	if sale.Status == "WAIT_RETURN" {
		if _, err = store.hgSimReviewAfterSale(ctx, seller, hgSimSaleReviewInput{ShopID: shop, SaleID: sale.ID, RequestID: util.GenerateBusinessID("CAPRECV"), Version: sale.Version, Decision: "receiveReturn", ProofRef: util.GenerateBusinessID("SIMRETURN")}); err != nil {
			t.Fatal(err)
		}
	}
	// 真实完成退款，随后重放100次原订单完成事件。
	if err = store.hgSimRefundOrder(ctx, sale.ID); err != nil {
		t.Fatal(err)
	}
	afterRefund, err := repo.HGProfile(ctx, buyer)
	if err != nil || afterRefund.Experience != 0 {
		t.Fatalf("全额退款后未撤销本订单 EXP：退款后=%d err=%v", afterRefund.Experience, err)
	}
	rows, err := db.QueryContext(ctx, q.HGMembershipFixtureOrderOutboxSQL, topic, buyer, hgevent.HGOrderGrowthEvent)
	if err != nil {
		t.Fatal(err)
	}
	type orderEvent struct {
		eventID  string
		envelope events.EventEnvelope
	}
	var found []orderEvent
	for rows.Next() {
		var raw []byte
		var item orderEvent
		if err := rows.Scan(&item.eventID, &raw); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &item.envelope); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		found = append(found, item)
	}
	rows.Close()
	if len(found) < 2 {
		t.Fatalf("未找到完成和退款的订单成长 Outbox：%d", len(found))
	}
	eventID, envelope := found[0].eventID, found[0].envelope
	replay := sync.WaitGroup{}
	errs := make(chan error, 100)
	for range 100 {
		replay.Add(1)
		go func() {
			defer replay.Done()
			_, err := repo.HGSyncOrderGrowth(ctx, eventID, envelopePayload(t, envelope), zone)
			errs <- err
		}()
	}
	replay.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("100 次同事件同步出现失败：%v", err)
		}
	}
	if afterReplay, err := repo.HGProfile(ctx, buyer); err != nil || afterReplay.Experience != afterRefund.Experience {
		t.Fatalf("同成长事件 100 次重投改变了 EXP：%+v %v", afterReplay, err)
	}

	// P0 回归：同一买家全额退款后再次下单并确认收货第二笔，必须独立入账而不再触发 Inbox 冲突。
	order2 := hgSimFixtureOrder(t, ctx, store, buyer, product, sku)
	card2, err := store.HGSimCard(ctx, buyer)
	if err != nil {
		t.Fatal(err)
	}
	actor2 := hgSimActor{user: buyer, session: util.GenerateBusinessID("SIMSESSION")}
	input2, _ := hgSimFixturePayment(t, ctx, store, actor2, order2, card2, "314159")
	if view2, err := store.hgConfirmSimPayment(ctx, actor2, input2); err != nil || view2.Status != trade.HGSimPaid {
		t.Fatalf("第二笔订单支付失败：%v", err)
	}
	if _, err := store.hgSimFulfill(ctx, seller, "pack", hgSimFulfillmentInput{ShopID: shop, OrderID: order2.OrderID,
		Version: hgSimOrderMust(t, ctx, store, buyer, order2.OrderID).Version, RequestID: util.GenerateBusinessID("SIMFULREQ")}); err != nil {
		t.Fatal(err)
	}
	p2 := hgSimFulfillmentInput{ShopID: shop, OrderID: order2.OrderID, Version: hgSimOrderMust(t, ctx, store, buyer, order2.OrderID).Version,
		RequestID: util.GenerateBusinessID("SIMFULREQ"), PickupAddressID: sellerAddress,
		WindowStart: time.Now().Add(time.Hour), WindowEnd: time.Now().Add(2 * time.Hour)}
	picked2, err := store.hgSimFulfill(ctx, seller, "pickup", p2)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.hgSimRunPickup(ctx, picked2.ShipmentID); err != nil {
		t.Fatal(err)
	}
	item2, err := hgSimReadShipment(ctx, db, picked2.ShipmentID)
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []trade.HGTradeState{trade.HGSimCarrierAccepted, trade.HGSimInTransit, trade.HGSimDelivered} {
		if err := store.hgSimRecordTracking(ctx, "carrier:fixture", hgSimTrackingEvent{ID: util.GenerateBusinessID("SIMTRACK"),
			ShipmentID: item2.id, Carrier: item2.carrier, Waybill: item2.waybill, State: state, OccurredAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.hgSimConfirmReceipt(ctx, buyer, order2.OrderID, hgSimOrderMust(t, ctx, store, buyer, order2.OrderID).Version, false); err != nil {
		t.Fatalf("同一买家第二笔确认收货失败：%v", err)
	}
	if afterSecond, err := repo.HGProfile(ctx, buyer); err != nil || afterSecond.Experience != uint64(order2.AmountMinor/1000) {
		t.Fatalf("第二笔订单收货成长入账错误：%+v %v", afterSecond, err)
	}
}

func envelopePayload(t *testing.T, envelope events.EventEnvelope) hgevent.HGOrderGrowthChanged {
	t.Helper()
	var payload hgevent.HGOrderGrowthChanged
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	return payload
}
