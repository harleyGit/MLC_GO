package commerce

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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
	const specs = `{"颜色":"冰川白","容量":"256GB"}`
	hgSimExecFixture(t, ctx, db, q.HGCommerceFixtureSKUSpecsSQL, specs, specs, sku, product)
	buyer, other := hgSimFixtureBuyer(t, ctx, db), hgSimFixtureBuyer(t, ctx, db)
	address := hgSimFixtureAddress(t, ctx, db, buyer)
	input := trade.HGSimQuoteInput{ProductID: product, SKUID: sku, Quantity: 1, AddressID: address}
	invalidQuantity := input
	invalidQuantity.Quantity = 11
	if _, err := store.HGQuoteSimOrder(ctx, buyer, invalidQuantity); hgerrors.Resolve(err).Code != hgerrors.HGCommonInvalidParam {
		t.Fatalf("超出数量上限的报价必须拒绝：%v", err)
	}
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
	wantSpecs := func(raw json.RawMessage) {
		t.Helper()
		var values map[string]string
		if err := json.Unmarshal(raw, &values); err != nil || values["颜色"] != "冰川白" || values["容量"] != "256GB" {
			t.Fatalf("报价或订单没有保留成交 SKU 快照：%v", err)
		}
	}
	wantSpecs(quote.Specs)
	wantSpecs(order.Specs)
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

func TestHGSimCreateSameRequestConcurrencyMySQL(t *testing.T) {
	db, ctx := hgSimTestDB(t, hgSimSchemaVersion)
	hgCheckConcurrentOrders(t, ctx, db)
}

// hgCheckConcurrentOrders 在专用测试表检查同一报价的并发重试只创建一张订单及一笔预占。
func hgCheckConcurrentOrders(t *testing.T, ctx context.Context, db *sql.DB) {
	t.Helper()
	store := hgSimTestStore(t, db, ctx)
	for _, requests := range []int{100, 1000} {
		product, sku, _, seller := hgSimFixtureCatalog(t, ctx, db, 1)
		buyer := hgSimFixtureBuyer(t, ctx, db)
		address := hgSimFixtureAddress(t, ctx, db, buyer)
		quote, err := store.HGQuoteSimOrder(ctx, buyer, trade.HGSimQuoteInput{ProductID: product, SKUID: sku, AddressID: address, Quantity: 1})
		if err != nil {
			t.Fatal(err)
		}
		command := trade.HGSimCreateInput{QuoteID: quote.ID, RequestID: util.GenerateBusinessID("SIMSAME")}
		type hgResult struct {
			order trade.HGSimOrderView // 同一请求的权威订单及支付单。
			err   error                // 原请求必须成功回放，不能返回售罄。
		}
		start := make(chan struct{})
		results := make(chan hgResult, requests)
		for range requests {
			go func() {
				<-start
				order, err := store.HGCreateSimOrder(ctx, buyer, command)
				results <- hgResult{order, err}
			}()
		}
		close(start)
		first := <-results
		if first.err != nil || first.order.OrderID == "" || first.order.PaymentID == "" {
			t.Fatalf("同原请求未生成权威单据：%v", first.err)
		}
		for range requests - 1 {
			replay := <-results
			if replay.err != nil || replay.order.OrderID != first.order.OrderID || replay.order.PaymentID != first.order.PaymentID {
				t.Errorf("并发相同请求未恢复同一单据：%v", replay.err)
			}
		}
		stock, err := HGNewOrderStore(db).HGStock(ctx, seller, product, "BLACK")
		if err != nil || stock.Available != 0 || stock.Reserved != 1 || stock.Sold != 0 {
			t.Fatalf("同原请求只允许一次预占：%+v %v", stock, err)
		}
	}
}

func TestHGSimCursorScopes(t *testing.T) {
	store := &HGSimTradeStore{addressKey: make([]byte, 32)}
	cursor := store.hgSignSimCursor("buyer:one:PAID", 500)
	if got, err := store.hgSimCursor("buyer:one:PAID", cursor); err != nil || got != 500 {
		t.Fatal("本人同筛选游标不一致", err)
	}
	for _, scope := range []string{"buyer:one:SHIPPING", "buyer:two:PAID", "shop:one:PAID"} {
		if _, err := store.hgSimCursor(scope, cursor); err == nil {
			t.Fatalf("游标不能跨主体与筛选：%s", scope)
		}
	}
}

func TestHGSimBuyerOrderPagesMySQL(t *testing.T) {
	db, ctx := hgSimTestDB(t, hgSimSchemaVersion)
	store := hgSimTestStore(t, db, ctx)
	product, sku, _, _ := hgSimFixtureCatalog(t, ctx, db, 52)
	buyer, other := hgSimFixtureBuyer(t, ctx, db), hgSimFixtureBuyer(t, ctx, db)
	oldest := hgSimFixtureOrder(t, ctx, store, buyer, product, sku)
	if _, err := store.HGCancelSimOrder(ctx, buyer, oldest.OrderID); err != nil {
		t.Fatal(err)
	}
	for range 51 {
		hgSimFixtureOrder(t, ctx, store, buyer, product, sku)
	}
	first, err := store.hgSimOrders(ctx, buyer, "", "", "")
	if err != nil || len(first.Items) != 50 || first.NextCursor == "" ||
		!slices.Contains(first.Items[0].AllowedActions, "pay") {
		t.Fatalf("本人第一页缺少游标或付款动作：数量=%d, 错误=%v", len(first.Items), err)
	}
	second, err := store.hgSimOrders(ctx, buyer, "", first.NextCursor, "")
	if err != nil || len(second.Items) != 2 || second.Items[1].OrderID != oldest.OrderID || second.NextCursor != "" ||
		slices.ContainsFunc(first.Items, func(order trade.HGSimOrderView) bool { return order.OrderID == second.Items[0].OrderID }) {
		t.Fatalf("游标翻页出现遗漏或重复：数量=%d, 错误=%v", len(second.Items), err)
	}
	filtered, err := store.hgSimOrders(ctx, buyer, string(trade.HGSimClosed), "", "")
	if err != nil || len(filtered.Items) != 0 || filtered.NextCursor == "" {
		t.Fatalf("稀疏筛选仍须返回下一页：%v", err)
	}
	filtered, err = store.hgSimOrders(ctx, buyer, string(trade.HGSimClosed), filtered.NextCursor, "")
	if err != nil || len(filtered.Items) != 1 || filtered.Items[0].OrderID != oldest.OrderID || len(filtered.Items[0].AllowedActions) != 0 {
		t.Fatalf("筛选续页未取到唯一取消单：%v", err)
	}
	if _, err = store.hgSimOrders(ctx, other, "", first.NextCursor, ""); hgerrors.Resolve(err).Code != hgerrors.HGCommonInvalidParam {
		t.Fatalf("游标不得跨买家：%v", err)
	}
	if found, err := store.hgSimOrders(ctx, other, "", "", oldest.OrderID); err != nil || len(found.Items) != 0 {
		t.Fatalf("精确搜索泄漏他人订单：%v", err)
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
	latencies := make([]time.Duration, requests) // 阶梯基线外单独测量的单 SKU 突刺，每请求一个槽。
	before := db.Stats()
	for i, input := range quotes {
		running.Add(1)
		go func(index int, buyer string, request trade.HGSimCreateInput) {
			defer running.Done()
			<-start
			began := time.Now()
			_, err := store.HGCreateSimOrder(ctx, buyer, request)
			latencies[index] = time.Since(began)
			switch {
			case err == nil:
				success.Add(1)
			case hgerrors.Resolve(err).Code == hgerrors.HGMallStockInsufficient:
				exhausted.Add(1)
			default:
				failures <- err
			}
		}(i, owners[i%buyers], input)
	}
	began := time.Now()
	close(start)
	running.Wait()
	elapsed := time.Since(began)
	close(failures)
	if err := <-failures; err != nil {
		t.Fatal(err)
	}
	stock, err := HGNewOrderStore(db).HGStock(ctx, seller, product, "BLACK")
	if err != nil || success.Load() != 100 || exhausted.Load() != 900 || stock.Available != 0 || stock.Reserved != 100 || stock.Sold != 0 {
		t.Fatalf("库存竞争不守恒：成功=%d 售罄=%d 库存=%+v 错误=%v", success.Load(), exhausted.Load(), stock, err)
	}
	slices.Sort(latencies)
	after := db.Stats()
	t.Logf("热点 sku: 请求=%d 成功=%d 售罄=%d 非预期错误=0 吞吐=%.1f/s p95=%s p99=%s 池等待=%d/%s",
		requests, success.Load(), exhausted.Load(), float64(requests)/elapsed.Seconds(), latencies[949], latencies[989],
		after.WaitCount-before.WaitCount, after.WaitDuration-before.WaitDuration)
}
