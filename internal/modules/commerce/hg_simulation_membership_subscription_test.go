package commerce

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	member "MLC_GO/internal/modules/membership/service"
	"MLC_GO/internal/modules/trade"
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"github.com/go-sql-driver/mysql"
	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/semaphore"
)

// hgSimMembershipTestDB 直接连接显式指定的独占 Unix socket，避免先连 TCP 再校验已禁用 TCP。
func hgSimMembershipTestDB(t *testing.T) (*sql.DB, context.Context) {
	t.Helper()
	if os.Getenv("MLC_COMMERCE_INTEGRATION") != "1" || os.Getenv("MLC_MEMBERSHIP_TEST_SOCKET") == "" ||
		os.Getenv("MLC_TRADE_SIMULATION_ID") != "mlc-membership-p04-isolated" {
		t.Skip("需要独立会员交易环境")
	}
	if os.Getenv("SERVER_ENV") != "debug" || os.Getenv("MLC_COMMERCE_TEST_REDIS_ADDR") != "127.0.0.1:49197" {
		t.Fatal("只允许隔离 debug 进程和独占 Redis")
	}
	socket, err := filepath.EvalSymlinks(os.Getenv("MLC_MEMBERSHIP_TEST_SOCKET"))
	if err != nil || filepath.Base(socket) != "m.sock" || !strings.HasPrefix(filepath.Base(filepath.Dir(socket)), "mlc-membership.") {
		t.Fatal("需要专用 MySQL socket")
	}
	dsn := mysql.Config{User: "root", Net: "unix", Addr: socket, DBName: "HG_MLC_DB", ParseTime: true, Loc: time.UTC}
	db, err := sql.Open("mysql", dsn.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(12)
	db.SetMaxIdleConns(12)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	t.Cleanup(cancel)
	var isolated bool
	if err := db.QueryRowContext(ctx, q.HGMembershipFixtureIsolatedSQL, filepath.Join(filepath.Dir(socket), "mysql")+"/").Scan(&isolated); err != nil || !isolated {
		t.Fatal("未确认专用数据库", err)
	}
	return db, ctx
}

func TestHGSimMembershipSubscriptionMySQL(t *testing.T) {
	db, ctx := hgSimMembershipTestDB(t)
	store := hgSimTestStore(t, db, ctx)
	if err := store.HGConfigureMembershipGrowth(true, "mlc-membership-p04"); err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(&redis.Options{Addr: os.Getenv("MLC_COMMERCE_TEST_REDIS_ADDR"), DB: 9})
	t.Cleanup(func() { _ = client.Close() })
	store.pin = &hgSimPINSecurity{pepper: bytes.Repeat([]byte{8}, 32), redis: client, limit: semaphore.NewWeighted(4)}
	svc := member.HGNewSubscriptionService(db, "mlc-membership-p04")
	product, sku, shop, seller := hgSimFixtureCatalog(t, ctx, db, 10)
	hgSimExecFixture(t, ctx, db, q.HGMembershipFixtureCardSQL, product)
	hgSimExecFixture(t, ctx, db, q.HGMembershipFixtureSKUPriceSQL, 1500, sku)
	plan := util.GenerateBusinessID("VIPT")
	hgSimExecFixture(t, ctx, db, q.HGMembershipFixturePlanSQL, plan, "VIP_30D")
	hgSimExecFixture(t, ctx, db, q.HGMembershipFixtureBindSQL, sku, plan)
	buyer := hgSimFixtureBuyer(t, ctx, db)
	create := func() trade.HGSimOrderView {
		t.Helper()
		quote, price, err := svc.HGPurchaseQuote(ctx, buyer, plan, store)
		if err != nil || price.PayCent != 1500 || quote.AddressID != "" {
			t.Fatalf("会员报价失败 %v", err)
		}
		request := util.GenerateBusinessID("SIMREQ")
		order, err := svc.HGCreateOrder(ctx, buyer, quote.ID, request, store)
		if err != nil || !order.MembershipCard {
			t.Fatalf("会员下单失败 %v", err)
		}
		replay, err := svc.HGCreateOrder(ctx, buyer, quote.ID, request, store)
		if err != nil || replay.PaymentID != order.PaymentID {
			t.Fatal("建单重放失败", err)
		}
		return order
	}
	first := create()
	card, err := store.HGActivateSimCard(ctx, buyer)
	if err != nil {
		t.Fatal(err)
	}
	const pin = "314159" // 专用测试买家的模拟支付密码。
	salt, digest, err := store.pin.hgNewHash(pin)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.hgTransact(ctx, func(tx *sql.Tx) error { return hgSimStorePIN(ctx, tx, buyer, salt, digest, false) }); err != nil {
		t.Fatal(err)
	}
	actor := hgSimActor{user: buyer, session: util.GenerateBusinessID("SIMSESSION")}
	firstInput, _ := hgSimFixturePayment(t, ctx, store, actor, first, card, pin)
	if _, err := store.hgConfirmSimPayment(ctx, actor, firstInput); err != nil {
		t.Fatal(err)
	}
	rows, _, err := svc.HGOrdersPage(ctx, buyer, "")
	if err != nil || len(rows) != 1 || rows[0].PaymentStatus != "paid" || rows[0].FulfillmentStatus != "processing" {
		t.Fatal("付款与履约状态未分离", rows, err)
	}
	run := func(n int, call func(int) error) {
		t.Helper()
		var wg sync.WaitGroup
		errs := make(chan error, n)
		for i := range n {
			wg.Add(1)
			go func() { defer wg.Done(); errs <- call(i) }()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	run(100, func(int) error { _, err := store.hgConfirmSimPayment(ctx, actor, firstInput); return err })
	cardAfter, err := store.HGSimCard(ctx, buyer)
	if err != nil || cardAfter.BalanceMinor != card.BalanceMinor-first.AmountMinor {
		t.Fatal("付款确认重放产生额外扣款", err)
	}
	run(100, func(int) error { return svc.HGFulfillOrder(ctx, first.OrderID) })
	initial, err := svc.HGSubscription(ctx, buyer)
	if err != nil || initial.Version != 1 || initial.ExpireAt.Sub(initial.EffectiveAt) != 30*24*time.Hour {
		t.Fatal("重复开通", initial, err)
	}
	if reason, err := hgSimAuditOrderReason(ctx, db, first.OrderID); err != nil || reason != "" {
		t.Fatal("虚拟订单对账异常", reason, err)
	}
	orders := []trade.HGSimOrderView{create(), create()}
	run(2, func(i int) error {
		actor := hgSimActor{user: buyer, session: util.GenerateBusinessID("SIMSESSION")}
		input, _ := hgSimFixturePayment(t, ctx, store, actor, orders[i], card, "314159")
		if _, err := store.hgConfirmSimPayment(ctx, actor, input); err != nil {
			return err
		}
		return svc.HGFulfillOrder(ctx, orders[i].OrderID)
	})
	renewed, err := svc.HGSubscription(ctx, buyer)
	if err != nil || renewed.Version != 3 || renewed.ExpireAt.Sub(initial.ExpireAt) != 60*24*time.Hour {
		t.Fatal("并行续费未累计", renewed, err)
	}
	sale, err := store.hgSimRequestAfterSale(ctx, buyer, hgSimSaleInput{OrderID: first.OrderID, Quantity: 1, Reason: "会员退款测试", RequestID: util.GenerateBusinessID("SALE")})
	if err != nil || sale.RequiresReturn {
		t.Fatal("虚拟售后异常", err)
	}
	if _, err := store.hgSimReviewAfterSale(ctx, seller, hgSimSaleReviewInput{ShopID: shop, SaleID: sale.ID, RequestID: util.GenerateBusinessID("REVIEW"), Version: sale.Version, Decision: "approve"}); err != nil {
		t.Fatal(err)
	}
	if err := store.hgSimRefundOrder(ctx, sale.ID); err != nil {
		t.Fatal(err)
	}
	if err := svc.HGFulfillOrder(ctx, first.OrderID); err != nil {
		t.Fatal(err)
	}
	after, err := svc.HGSubscription(ctx, buyer)
	if err != nil || after.ExpireAt.Sub(initial.ExpireAt) != 30*24*time.Hour || after.Version != 4 {
		t.Fatal("退款撤销时长异常", after, err)
	}
	if reason, err := hgSimAuditOrderReason(ctx, db, first.OrderID); err != nil || reason != "" {
		t.Fatal("退款后对账异常", reason, err)
	}
	hgSimExecFixture(t, ctx, db, q.HGMembershipFixtureExpirySQL, buyer)
	if _, err := svc.HGExpireDue(ctx); err != nil {
		t.Fatal(err)
	}
	sub, err := svc.HGSubscription(ctx, buyer)
	if err != nil || sub.Status != "expired" {
		t.Fatal("过期状态不符", err)
	}
	svipProduct, svipSKU, _, _ := hgSimFixtureCatalog(t, ctx, db, 10)
	svipPlan := util.GenerateBusinessID("SVIPT")
	hgSimExecFixture(t, ctx, db, q.HGMembershipFixturePlanSQL, svipPlan, "SVIP_30D")
	hgSimExecFixture(t, ctx, db, q.HGMembershipFixtureCardSQL, svipProduct)
	hgSimExecFixture(t, ctx, db, q.HGMembershipFixtureSKUPriceSQL, 2500, svipSKU)
	hgSimExecFixture(t, ctx, db, q.HGMembershipFixtureBindSQL, svipSKU, svipPlan)
	svipQuote, svipPrice, err := svc.HGPurchaseQuote(ctx, buyer, svipPlan, store)
	if err != nil || svipPrice.Kind != "NEW" || svipPrice.PayCent != 2500 {
		t.Fatal("过期后 SVIP 新购报价错误", err)
	}
	svipOrder, err := svc.HGCreateOrder(ctx, buyer, svipQuote.ID, util.GenerateBusinessID("SIMREQ"), store)
	if err != nil {
		t.Fatal(err)
	}
	svipInput, _ := hgSimFixturePayment(t, ctx, store, actor, svipOrder, card, pin)
	if _, err = store.hgConfirmSimPayment(ctx, actor, svipInput); err != nil {
		t.Fatal(err)
	}
	if _, err = svc.HGRetryPending(ctx); err != nil {
		t.Fatal(err)
	}
	newCycle, err := svc.HGSubscription(ctx, buyer)
	if err != nil || newCycle.Type != "svip" || newCycle.ExpireAt.Sub(newCycle.EffectiveAt) != 30*24*time.Hour {
		t.Fatal("SVIP 队列恢复未开通", newCycle, err)
	}
	t.Log("100 次付款确认重放、100 次履约、两笔并行续费、退款撤销、到期及 SVIP 队列恢复通过")
}
