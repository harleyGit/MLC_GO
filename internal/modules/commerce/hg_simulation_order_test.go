package commerce

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"MLC_GO/internal/modules/trade"
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"MLC_GO/internal/response/hgerrors"
)

func hgSimExecFixture(t *testing.T, ctx context.Context, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(ctx, query, args...); err != nil {
		t.Fatal(err)
	}
}

func hgSimFixtureCatalog(t *testing.T, ctx context.Context, db *sql.DB, stock int64) (product, sku, shop, seller string) {
	t.Helper()
	product, sku, shop, seller = util.GenerateBusinessID("SIMPROD"), util.GenerateBusinessID("SIMSKU"), util.GenerateBusinessID("SIMSHOP"), hgSimFixtureBuyer(t, ctx, db)
	category := util.GenerateBusinessID("SIMCAT")
	hgSimExecFixture(t, ctx, db, q.HGCommerceFixtureMerchantSQL, shop, seller, "隔离店铺")
	hgSimExecFixture(t, ctx, db, q.HGCommerceFixtureCategorySQL, category, "隔离类目")
	hgSimExecFixture(t, ctx, db, q.HGCommerceFixtureProductSQL, product, shop, category)
	hgSimExecFixture(t, ctx, db, q.HGCommerceFixtureVersionSQL, product, "隔离实物商品")
	hgSimExecFixture(t, ctx, db, q.HGCommerceFixtureSKUSQL, sku, product)
	hgSimExecFixture(t, ctx, db, q.HGCommerceFixtureStockSQL, product)
	if delta := stock - 10; delta != 0 {
		hgSimExecFixture(t, ctx, db, q.HGCommerceStockAdjustSQL, delta, product, "BLACK", 1, delta, delta)
	}
	return
}

func hgSimFixtureAddress(t *testing.T, ctx context.Context, db *sql.DB, buyer string) string {
	t.Helper()
	address := util.GenerateBusinessID("SIMADDR")
	hgSimExecFixture(t, ctx, db, q.HGCommerceFixtureAddressSQL, address, buyer, "测试收件人", "00000000000", "隔离", "test", "test", "测试地址")
	return address
}

func TestHGSimQuoteReplayCancelMySQL(t *testing.T) {
	db, ctx := hgSimTestDB(t, hgSimSchemaVersion)
	store := hgSimTestStore(t, db, ctx)
	product, sku, _, _ := hgSimFixtureCatalog(t, ctx, db, 1)
	buyer, other := hgSimFixtureBuyer(t, ctx, db), hgSimFixtureBuyer(t, ctx, db)
	address := hgSimFixtureAddress(t, ctx, db, buyer)
	input := trade.HGSimQuoteInput{ProductID: product, SKUID: sku, Quantity: 1, AddressID: address}
	if _, err := store.HGQuoteSimOrder(ctx, other, input); hgerrors.Resolve(err).Code != hgerrors.HGCommonNotFound {
		t.Fatalf("其他买家不得使用此地址：%v", err)
	}
	quote, err := store.HGQuoteSimOrder(ctx, buyer, input)
	if err != nil {
		t.Fatal(err)
	}
	hgSimExecFixture(t, ctx, db, q.HGSimFixtureChangeAddressSQL, "更新后的测试地址", address, buyer)
	command := trade.HGSimCreateInput{QuoteID: quote.ID, RequestID: util.GenerateBusinessID("SIMREQ")}
	if _, err = store.HGCreateSimOrder(ctx, buyer, command); hgerrors.Resolve(err).Code != hgerrors.HGMallQuoteChanged {
		t.Fatalf("地址变更后的报价必须拒绝：%v", err)
	}
	quote, err = store.HGQuoteSimOrder(ctx, buyer, input)
	if err != nil {
		t.Fatal(err)
	}
	command.QuoteID = quote.ID
	hgSimExecFixture(t, ctx, db, q.HGCommerceOfferInsertSQL, product, "BLACK", 120, nil, false)
	if _, err = store.HGCreateSimOrder(ctx, buyer, command); hgerrors.Resolve(err).Code != hgerrors.HGMallQuoteChanged {
		t.Fatalf("更新实际售价后的报价必须拒绝：%v", err)
	}
	quote, err = store.HGQuoteSimOrder(ctx, buyer, input)
	if err != nil {
		t.Fatal(err)
	}
	command.QuoteID = quote.ID
	order, err := store.HGCreateSimOrder(ctx, buyer, command)
	if err != nil || order.Status != trade.HGSimPendingPayment || order.PaymentID == "" || order.AmountMinor != 120 {
		t.Fatalf("建单结果不符：%+v %v", order, err)
	}
	if duplicate, err := store.HGCreateSimOrder(ctx, buyer, command); err != nil || duplicate.OrderID != order.OrderID {
		t.Fatalf("同请求未恢复原订单：%v", err)
	}
	different := command
	different.RequestID = util.GenerateBusinessID("SIMREQ")
	if _, err = store.HGCreateSimOrder(ctx, buyer, different); hgerrors.Resolve(err).Code != hgerrors.HGCommonIdempotencyConflict {
		t.Fatalf("同报价不同请求不得生成第二单：%v", err)
	}
	if _, err = HGNewOrderStore(db).HGOrder(ctx, buyer, order.OrderID); !errors.Is(err, ErrHGForbidden) {
		t.Fatalf("旧入口可读取新模式订单：%v", err)
	}
	if detail, err := store.hgSimReadAddress(ctx, buyer, order.OrderID); err != nil || detail.Detail != "更新后的测试地址" {
		t.Fatalf("加密收件快照读取失败：%v", err)
	}
	if _, err = store.HGCancelSimOrder(ctx, other, order.OrderID); hgerrors.Resolve(err).Code != hgerrors.HGMallOrderNotFound {
		t.Fatalf("他人关单应按未找到处理：%v", err)
	}
	for range 2 {
		closed, err := store.HGCancelSimOrder(ctx, buyer, order.OrderID)
		if err != nil || closed.Status != trade.HGSimClosed || closed.Version != 2 {
			t.Fatalf("关闭只应发生一次：%+v %v", closed, err)
		}
	}
}

func TestHGSimInventoryConcurrencyMySQL(t *testing.T) {
	db, ctx := hgSimTestDB(t, hgSimSchemaVersion)
	store := hgSimTestStore(t, db, ctx)
	product, sku, _, seller := hgSimFixtureCatalog(t, ctx, db, 100)
	const requests = 1000
	const buyers = 24
	var owners [buyers]string
	var quotes [requests]trade.HGSimCreateInput
	for i := range owners {
		owners[i] = hgSimFixtureBuyer(t, ctx, db)
		address := hgSimFixtureAddress(t, ctx, db, owners[i])
		for n := i; n < requests; n += buyers {
			quote, err := store.HGQuoteSimOrder(ctx, owners[i], trade.HGSimQuoteInput{
				ProductID: product, SKUID: sku, AddressID: address, Quantity: 1,
			})
			if err != nil {
				t.Fatal(err)
			}
			quotes[n] = trade.HGSimCreateInput{QuoteID: quote.ID, RequestID: util.GenerateBusinessID("SIMREQ")}
		}
	}
	var success, exhausted atomic.Uint64
	var running sync.WaitGroup
	failures := make(chan error, requests)
	start := make(chan struct{})
	for i, input := range quotes {
		running.Add(1)
		go func(buyer string, request trade.HGSimCreateInput) {
			defer running.Done()
			<-start
			_, err := store.HGCreateSimOrder(ctx, buyer, request)
			switch {
			case err == nil:
				success.Add(1)
			case hgerrors.Resolve(err).Code == hgerrors.HGMallStockInsufficient:
				exhausted.Add(1)
			default:
				failures <- err
			}
		}(owners[i%buyers], input)
	}
	close(start)
	running.Wait()
	close(failures)
	if err := <-failures; err != nil {
		t.Fatal(err)
	}
	stock, err := HGNewOrderStore(db).HGStock(ctx, seller, product, "BLACK")
	if err != nil || success.Load() != 100 || exhausted.Load() != 900 || stock.Available != 0 || stock.Reserved != 100 || stock.Sold != 0 {
		t.Fatalf("库存竞争不守恒：成功=%d 售罄=%d 库存=%+v 错误=%v", success.Load(), exhausted.Load(), stock, err)
	}
}
