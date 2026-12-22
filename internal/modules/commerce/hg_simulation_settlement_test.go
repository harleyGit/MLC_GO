package commerce

import (
	"bytes"
	"net"
	"os"
	"slices"
	"testing"
	"time"

	"MLC_GO/internal/modules/trade"
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"MLC_GO/internal/response/hgerrors"

	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/semaphore"
)

func TestHGSimReceiptPolicy(t *testing.T) {
	store := &HGSimTradeStore{receiptAfter: 7 * 24 * time.Hour}
	if err := store.HGConfigureSimReceiptPolicy("60", "300"); err != nil ||
		store.receiptAfter != time.Minute || store.settlementDelay != 5*time.Minute {
		t.Fatalf("不能独立配置确认与结算间隔：%v", err)
	}
	for _, invalid := range []string{"0", "-1", "9999999999999999", "2592001"} {
		if err := store.HGConfigureSimReceiptPolicy(invalid, ""); err == nil {
			t.Errorf("接受越界自动确认间隔：%s", invalid)
		}
	}
	if err := store.HGConfigureSimReceiptPolicy("", "604801"); err == nil {
		t.Fatal("接受超过七天的结算等待")
	}
}

func TestHGSimReceiptAndSettlementMySQL(t *testing.T) {
	db, ctx := hgSimTestDB(t, hgSimSchemaVersion)
	address := os.Getenv("MLC_COMMERCE_TEST_REDIS_ADDR")
	host, port, err := net.SplitHostPort(address)
	if err != nil || host != "127.0.0.1" || port == "" || port == "6379" {
		t.Skip("结算验收要求隔离 Redis 付款")
	}
	client := redis.NewClient(&redis.Options{Addr: address, DB: 9})
	t.Cleanup(func() { _ = client.Close() })
	store := hgSimTestStore(t, db, ctx)
	store.pin = &hgSimPINSecurity{pepper: bytes.Repeat([]byte{9}, 32), redis: client, limit: semaphore.NewWeighted(4)}
	if err = store.HGConfigureSimReceiptPolicy("", "90"); err != nil {
		t.Fatal(err)
	}
	product, sku, shop, seller := hgSimFixtureCatalog(t, ctx, db, 1)
	hgSimExecFixture(t, ctx, db, q.HGCommerceOfferInsertSQL, product, "BLACK", 599900, nil, false)
	buyer, other := hgSimFixtureBuyer(t, ctx, db), hgSimFixtureBuyer(t, ctx, db)
	order := hgSimFixtureOrder(t, ctx, store, buyer, product, sku)
	hgSimPayFixtureOrder(t, ctx, store, buyer, order)
	get := func() trade.HGSimOrderView {
		t.Helper()
		view, err := store.HGSimOrder(ctx, buyer, order.OrderID)
		if err != nil {
			t.Fatal(err)
		}
		return view
	}
	wantCode := func(err error, code hgerrors.Code) {
		t.Helper()
		if err == nil || hgerrors.Resolve(err).Code != code {
			t.Fatalf("预期业务码 %d，实际 %v", code, err)
		}
	}
	wantCode(store.hgSimConfirmReceipt(ctx, buyer, order.OrderID, get().Version, false), hgerrors.HGMallOrderNotDelivered)
	input := hgSimFulfillmentInput{ShopID: shop, OrderID: order.OrderID, Version: get().Version, RequestID: util.GenerateBusinessID("TESTPACK")}
	if _, err = store.hgSimFulfill(ctx, seller, "pack", input); err != nil {
		t.Fatal(err)
	}
	input.Version, input.RequestID, input.Waybill = get().Version, util.GenerateBusinessID("TESTWAYREQ"), util.GenerateBusinessID("TESTWAYBILL")
	shipment, err := store.hgSimFulfill(ctx, seller, "waybill", input)
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []trade.HGTradeState{trade.HGSimCarrierAccepted, trade.HGSimDelivered} {
		event := hgSimTrackingEvent{ID: util.GenerateBusinessID("SIMTRACK"), ShipmentID: shipment.ShipmentID,
			Carrier: hgSimManualCarrier, Waybill: input.Waybill, State: state, OccurredAt: time.Now()}
		if err = store.hgSimRecordTracking(ctx, "carrier:fixture", event); err != nil {
			t.Fatal(err)
		}
	}
	delivered := get()
	if !slices.Contains(delivered.AllowedActions, "confirmReceipt") {
		t.Fatal("可信签收后没有开放本人确认动作")
	}
	wantCode(store.hgSimConfirmReceipt(ctx, other, order.OrderID, delivered.Version, false), hgerrors.HGMallOrderNotFound)
	wantCode(store.hgSimConfirmReceipt(ctx, "", order.OrderID, 0, true), hgerrors.HGMallOrderStatusConflict)
	hgSimExecFixture(t, ctx, db, q.HGSimFixtureHoldFulfillmentSQL, true, order.OrderID)
	wantCode(store.hgSimConfirmReceipt(ctx, buyer, order.OrderID, delivered.Version, false), hgerrors.HGMallAfterSaleBlocked)
	hgSimExecFixture(t, ctx, db, q.HGSimFixtureHoldFulfillmentSQL, false, order.OrderID)
	hgSimExecFixture(t, ctx, db, q.HGSimReceiptScheduleSQL, time.Now().Add(-time.Second), order.OrderID)

	const workers = 30
	start := make(chan struct{})
	results := make(chan error, workers)
	for i := range workers {
		go func() {
			<-start
			if i%2 == 0 {
				results <- store.hgSimConfirmReceipt(ctx, "", order.OrderID, 0, true)
			} else {
				results <- store.hgSimConfirmReceipt(ctx, buyer, order.OrderID, delivered.Version, false)
			}
		}()
	}
	close(start)
	for range workers {
		if err = <-results; err != nil {
			t.Fatalf("本人/自动确认竞争无法恢复同一结果：%v", err)
		}
	}
	completed := get()
	if completed.Status != trade.HGSimCompleted || completed.SettlementStatus != trade.HGSimEligible ||
		completed.Version != delivered.Version+1 {
		t.Fatalf("确认没有只推进一次或虚假结算：%s %s %d", completed.Status, completed.SettlementStatus, completed.Version)
	}
	wantCode(store.hgSimSettleOrder(ctx, order.OrderID), hgerrors.HGMallOrderStatusConflict)
	hgSimExecFixture(t, ctx, db, q.HGSimFixtureSettlementDueSQL, order.OrderID)
	hgSimExecFixture(t, ctx, db, q.HGSimFixtureHoldFulfillmentSQL, true, order.OrderID)
	wantCode(store.hgSimSettleOrder(ctx, order.OrderID), hgerrors.HGMallAfterSaleBlocked)
	hgSimExecFixture(t, ctx, db, q.HGSimFixtureHoldFulfillmentSQL, false, order.OrderID)
	start = make(chan struct{})
	for range workers {
		go func() {
			<-start
			results <- store.hgSimSettleOrder(ctx, order.OrderID)
		}()
	}
	close(start)
	for range workers {
		if err = <-results; err != nil {
			t.Fatalf("结算并发未恢复同一结果：%v", err)
		}
	}
	final := get()
	if final.SettlementStatus != trade.HGSimSettled || final.Version != completed.Version+1 {
		t.Fatalf("结算状态或版本不符：%s %d", final.SettlementStatus, final.Version)
	}
	page, err := store.hgSimMerchantSettlements(ctx, seller, shop, "")
	if err != nil || len(page.Items) != 1 || page.Items[0].Net != 599900 || page.Items[0].SettledAt == nil {
		t.Fatalf("本店结算流水金额或状态不符：%v", err)
	}
	_, err = store.hgSimMerchantSettlements(ctx, other, shop, "")
	wantCode(err, hgerrors.HGCommonForbidden)
	var escrow, merchant, amount, net int64
	var lines int
	err = db.QueryRowContext(ctx, q.HGSimFixtureSettlementLedgerSQL, page.Items[0].ID).Scan(&escrow, &merchant, &amount, &lines, &net)
	if err != nil || escrow != 0 || merchant != 599900 || amount != 599900 || lines != 2 || net != 0 {
		t.Fatalf("结算后担保、商家、入账和净额不平：%d/%d/%d/%d/%d %v", escrow, merchant, amount, lines, net, err)
	}
}
