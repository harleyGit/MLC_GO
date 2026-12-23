package commerce

import (
	"bytes"
	"context"
	"net"
	"os"
	"testing"
	"time"

	"MLC_GO/internal/modules/trade"
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"MLC_GO/internal/response/hgerrors"

	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/semaphore"
)

func TestHGSimReviewReturnGate(t *testing.T) {
	sale := hgSimAfterSaleView{Status: trade.HGSimRequested, RequiresReturn: true}
	if next, err := hgSimReviewDecision(hgSimSaleReviewInput{Decision: "approve"}, sale); err != nil || next != trade.HGSimWaitReturn {
		t.Fatalf("已揽收必须先等退货：%s %v", next, err)
	}
	sale.Status = trade.HGSimWaitReturn
	if _, err := hgSimReviewDecision(hgSimSaleReviewInput{Decision: "receiveReturn"}, sale); err == nil {
		t.Fatal("缺少已核验退货凭证仍可进入退款")
	}
	if next, err := hgSimReviewDecision(hgSimSaleReviewInput{Decision: "receiveReturn", ProofRef: "RETURN-TEST"}, sale); err != nil || next != trade.HGSimRefundPending {
		t.Fatalf("验收退货后未进入可处理队列：%s %v", next, err)
	}
}

func TestHGSimRefundAndSettlementMySQL(t *testing.T) {
	db, ctx := hgSimTestDB(t, hgSimSchemaVersion)
	address := os.Getenv("MLC_COMMERCE_TEST_REDIS_ADDR")
	host, port, err := net.SplitHostPort(address)
	if err != nil || host != "127.0.0.1" || port == "" || port == "6379" {
		t.Skip("模拟退款验收需独占 Redis")
	}
	client := redis.NewClient(&redis.Options{Addr: address, DB: 9})
	t.Cleanup(func() { _ = client.Close() })
	store := hgSimTestStore(t, db, ctx)
	store.pin = &hgSimPINSecurity{pepper: bytes.Repeat([]byte{10}, 32), redis: client, limit: semaphore.NewWeighted(4)}
	product, sku, shop, seller := hgSimFixtureCatalog(t, ctx, db, 6)
	hgSimExecFixture(t, ctx, db, q.HGCommerceOfferInsertSQL, product, "BLACK", 599900, nil, false)
	buyer, stranger := hgSimFixtureBuyer(t, ctx, db), hgSimFixtureBuyer(t, ctx, db)
	addr := hgSimFixtureAddress(t, ctx, db, buyer)
	quote, err := store.HGQuoteSimOrder(ctx, buyer, trade.HGSimQuoteInput{ProductID: product, SKUID: sku, AddressID: addr, Quantity: 2})
	if err != nil {
		t.Fatal(err)
	}
	order, err := store.HGCreateSimOrder(ctx, buyer, trade.HGSimCreateInput{QuoteID: quote.ID, RequestID: util.GenerateBusinessID("ORDER")})
	if err != nil {
		t.Fatal(err)
	}
	hgSimPayFixtureOrder(t, ctx, store, buyer, order)
	// 维护窗口先关闭新增承诺；已付款查询、原卡退款和库存回补继续走同一事务。
	store.acceptNew = false
	if payment, err := store.hgSimCashier(ctx, buyer, order.PaymentID); err != nil || payment.AcceptNew || payment.Status != trade.HGSimPaid {
		t.Fatalf("维护期不可丢失已付款结果：%s %v", payment.Status, err)
	}
	if _, err := store.HGQuoteSimOrder(ctx, buyer, trade.HGSimQuoteInput{ProductID: product, SKUID: sku, AddressID: addr, Quantity: 1}); hgerrors.Resolve(err).Code != hgerrors.HGPaymentChannelUnavailable {
		t.Fatalf("维护期必须拒绝新报价：%v", err)
	}
	get := func() trade.HGSimOrderView {
		t.Helper()
		view, err := store.HGSimOrder(ctx, buyer, order.OrderID)
		if err != nil {
			t.Fatal(err)
		}
		return view
	}
	fulfill := hgSimFulfillmentInput{ShopID: shop, OrderID: order.OrderID, Version: get().Version, RequestID: util.GenerateBusinessID("PACK")}
	if _, err = store.hgSimFulfill(ctx, seller, "pack", fulfill); err != nil {
		t.Fatal(err)
	}
	fulfill.Version, fulfill.RequestID, fulfill.Waybill = get().Version, util.GenerateBusinessID("WAY"), util.GenerateBusinessID("BILL")
	if _, err = store.hgSimFulfill(ctx, seller, "waybill", fulfill); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		request := hgSimSaleInput{OrderID: order.OrderID, RequestID: util.GenerateBusinessID("SALE"), Quantity: 1, Reason: "隔离退款验收"}
		sale, err := store.hgSimRequestAfterSale(ctx, buyer, request)
		if err != nil || sale.Amount != 599900 || sale.Status != trade.HGSimRequested {
			t.Fatalf("售后未受理或金额偏差：%v", err)
		}
		other, err := store.hgSimRequestAfterSale(ctx, buyer, request)
		if err != nil || other.ID != sale.ID {
			t.Fatalf("原申请不能幂等恢复：%v", err)
		}
		view := get()
		if view.FulfillmentStatus != trade.HGSimPacked {
			t.Fatal("已有未揽收运单未撤销")
		}
		if err = store.hgSimRefundOrder(ctx, sale.ID); err != nil || get().RefundedMinor != int64(i)*599900 {
			t.Fatalf("未审核时资金改变：%v", err)
		}
		review := hgSimSaleReviewInput{ShopID: shop, SaleID: sale.ID, RequestID: util.GenerateBusinessID("REVIEW"), Version: sale.Version, Decision: "approve"}
		if _, err = store.hgSimReviewAfterSale(ctx, stranger, review); hgerrors.Resolve(err).Code != hgerrors.HGCommonForbidden {
			t.Fatalf("他人可审核本店售后：%v", err)
		}
		sale, err = store.hgSimReviewAfterSale(ctx, seller, review)
		if err != nil || sale.Status != trade.HGSimRefundPending {
			t.Fatalf("合法审核不能进入退款队列：%v", err)
		}
		results := make(chan error, 20)
		for range 20 {
			go func() { results <- store.hgSimRefundOrder(ctx, sale.ID) }()
		}
		for range 20 {
			if err = <-results; err != nil {
				t.Fatal(err)
			}
		}
		replay, err := store.hgSimReviewAfterSale(ctx, seller, review)
		if err != nil || replay.Status != trade.HGSimRefunded || replay.RefundID == "" {
			t.Fatalf("复查未得到退款权威终态：%v", err)
		}
		var status, lines int
		var refunded, ledger, net int64
		err = db.QueryRowContext(ctx, q.HGSimFixtureRefundLedgerSQL, replay.RefundID).Scan(&status, &refunded, &ledger, &lines, &net)
		if err != nil || status != 2 || refunded != 599900 || ledger != 599900 || lines != 2 || net != 0 {
			t.Fatalf("退款事实与两条分录不一致：%d %d %d %d %d %v", status, refunded, ledger, lines, net, err)
		}
		view = get()
		if view.RemainingQuantity != uint32(1-i) || view.RefundedMinor != int64(i+1)*599900 || view.PaymentStatus != trade.HGSimPaid {
			t.Fatalf("原支付及部分回补不一致：%s, %d 件, %d 分", view.PaymentStatus, view.RemainingQuantity, view.RefundedMinor)
		}
	}
	card, err := store.HGSimCard(ctx, buyer)
	if err != nil || card.BalanceMinor != 5000000 || get().Status != trade.HGSimRefunded {
		t.Fatalf("累计两次退款后原卡、终态错误：%d %v", card.BalanceMinor, err)
	}
	stock, err := HGNewOrderStore(db).HGStock(ctx, seller, product, "BLACK")
	if err != nil || stock.Available != 6 || stock.Reserved != 0 || stock.Sold != 0 {
		t.Fatalf("退款回补不守恒：%+v %v", stock, err)
	}

	store.acceptNew = true // 后续并发场景需要准备新的测试订单。
	receivedBuyer := hgSimFixtureBuyer(t, ctx, db)
	received := hgSimFixtureCompleteOrder(t, ctx, store, receivedBuyer, seller, shop, product, sku)
	claim := hgSimSaleInput{OrderID: received.OrderID, RequestID: util.GenerateBusinessID("SALE"), Quantity: 1, Reason: "已收货退回"}
	sale, err := store.hgSimRequestAfterSale(ctx, receivedBuyer, claim)
	if err != nil || !sale.RequiresReturn || sale.Status != trade.HGSimRequested {
		t.Fatalf("已完成待结算的订单不能申请退货：%v", err)
	}
	if err = store.hgSimSettleOrder(ctx, received.OrderID); hgerrors.Resolve(err).Code != hgerrors.HGMallAfterSaleBlocked {
		t.Fatalf("已经冻结的售后可被结算越过：%v", err)
	}
	review := hgSimSaleReviewInput{ShopID: shop, SaleID: sale.ID, RequestID: util.GenerateBusinessID("REVIEW"), Version: sale.Version, Decision: "approve"}
	sale, err = store.hgSimReviewAfterSale(ctx, seller, review)
	if err != nil || sale.Status != trade.HGSimWaitReturn {
		t.Fatalf("已揽收货物在未验收退货时进入退款：%v", err)
	}
	review.Version, review.RequestID, review.Decision, review.ProofRef = sale.Version, util.GenerateBusinessID("PROOF"), "receiveReturn", "RETURN-TEST"
	if _, err = store.hgSimReviewAfterSale(ctx, seller, review); err != nil {
		t.Fatal(err)
	}
	if err = store.hgSimRefundOrder(ctx, sale.ID); err != nil {
		t.Fatal(err)
	}
	end, err := store.HGSimOrder(ctx, receivedBuyer, received.OrderID)
	if err != nil || end.Status != trade.HGSimCompleted || end.AfterSaleStatus != trade.HGSimRefunded || end.SettlementStatus != "CANCELLED" {
		t.Fatalf("退货退款改写了历史确认事实，或尚有结算：%s/%s/%s %v", end.Status, end.AfterSaleStatus, end.SettlementStatus, err)
	}

	raceBuyer := hgSimFixtureBuyer(t, ctx, db)
	completed := hgSimFixtureCompleteOrder(t, ctx, store, raceBuyer, seller, shop, product, sku)
	settle := make(chan error, 1)
	go func() { settle <- store.hgSimSettleOrder(ctx, completed.OrderID) }()
	raceSale, err := store.hgSimRequestAfterSale(ctx, raceBuyer, hgSimSaleInput{OrderID: completed.OrderID, RequestID: util.GenerateBusinessID("SALE"), Quantity: 1, Reason: "并发售后"})
	settleErr := <-settle
	if err != nil || raceSale.RefundID != "" {
		t.Fatalf("结算竞争的售后结果无效：%v", err)
	}
	if settleErr == nil {
		if raceSale.Status != hgSimSaleManual || raceSale.Exception != "SETTLEMENT_FUNDED" {
			t.Fatal("已结算的款项被允诺自动退款")
		}
	} else if hgerrors.Resolve(settleErr).Code != hgerrors.HGMallAfterSaleBlocked || raceSale.Status != trade.HGSimRequested {
		t.Fatalf("结算竞争没有被售后门禁仲裁：%s %v", raceSale.Status, settleErr)
	} else {
		// 先拒绝竞争获胜的申请，再走已拨款分支，保证每次都检查该门禁。
		if _, err = store.hgSimReviewAfterSale(ctx, seller, hgSimSaleReviewInput{ShopID: shop, SaleID: raceSale.ID,
			RequestID: util.GenerateBusinessID("REJECT"), Version: raceSale.Version, Decision: "reject", Reason: "隔离验收关闭申请"}); err != nil {
			t.Fatal(err)
		}
		if err = store.hgSimSettleOrder(ctx, completed.OrderID); err != nil {
			t.Fatal(err)
		}
		raceSale, err = store.hgSimRequestAfterSale(ctx, raceBuyer, hgSimSaleInput{OrderID: completed.OrderID,
			RequestID: util.GenerateBusinessID("SALE"), Quantity: 1, Reason: "结算后售后"})
		if err != nil || raceSale.Status != hgSimSaleManual || raceSale.RefundID != "" {
			t.Fatalf("结算后必须保留人工工单：%v", err)
		}
	}
	_, err = store.hgSimReviewAfterSale(ctx, seller, hgSimSaleReviewInput{ShopID: shop, SaleID: raceSale.ID,
		RequestID: util.GenerateBusinessID("REVIEW"), Version: raceSale.Version, Decision: "approve"})
	if hgerrors.Resolve(err).Code != hgerrors.HGMallOrderStatusConflict {
		t.Fatalf("人工状态错误地承诺退款：%v", err)
	}
}

func hgSimFixtureCompleteOrder(t *testing.T, ctx context.Context, store *HGSimTradeStore, buyer, seller, shop, product, sku string) trade.HGSimOrderView {
	t.Helper()
	order := hgSimFixtureOrder(t, ctx, store, buyer, product, sku)
	hgSimPayFixtureOrder(t, ctx, store, buyer, order)
	paid, err := store.HGSimOrder(ctx, buyer, order.OrderID)
	if err != nil {
		t.Fatal(err)
	}
	input := hgSimFulfillmentInput{ShopID: shop, OrderID: order.OrderID, Version: paid.Version, RequestID: util.GenerateBusinessID("PACK")}
	if _, err = store.hgSimFulfill(ctx, seller, "pack", input); err != nil {
		t.Fatal(err)
	}
	input.Version, input.RequestID, input.Waybill = paid.Version+1, util.GenerateBusinessID("WAY"), util.GenerateBusinessID("BILL")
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
	if err = store.hgSimConfirmReceipt(ctx, buyer, order.OrderID, paid.Version+4, false); err != nil {
		t.Fatal(err)
	}
	return order
}
