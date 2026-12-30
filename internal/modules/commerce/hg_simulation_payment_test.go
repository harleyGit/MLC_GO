package commerce

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"net"
	"os"
	"sync"
	"testing"

	"MLC_GO/internal/modules/commerce/payment"
	"MLC_GO/internal/modules/trade"
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"MLC_GO/internal/response/hgerrors"

	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/semaphore"
)

func hgSimFixtureOrder(t *testing.T, ctx context.Context, store *HGSimTradeStore, buyer, product, sku string) trade.HGSimOrderView {
	t.Helper()
	address := hgSimFixtureAddress(t, ctx, store.db, buyer)
	quote, err := store.HGQuoteSimOrder(ctx, buyer, trade.HGSimQuoteInput{ProductID: product, SKUID: sku, AddressID: address, Quantity: 1})
	if err != nil {
		t.Fatal(err)
	}
	order, err := store.HGCreateSimOrder(ctx, buyer, trade.HGSimCreateInput{QuoteID: quote.ID, RequestID: util.GenerateBusinessID("SIMREQ")})
	if err != nil {
		t.Fatal(err)
	}
	return order
}

func hgSimFixturePayment(t *testing.T, ctx context.Context, store *HGSimTradeStore, actor hgSimActor, order trade.HGSimOrderView, card HGSimCardView, pin string) (hgSimConfirmInput, hgSimPINProof) {
	t.Helper()
	attempt := util.GenerateBusinessID("SIMATTEMPT")
	challenge, err := store.hgCreateSimChallenge(ctx, actor, hgSimChallengeInput{
		PaymentID: order.PaymentID, CardID: card.ID, Channel: payment.HGMLCCard, AttemptID: attempt,
	})
	if err != nil {
		t.Fatal(err)
	}
	input := hgSimConfirmInput{PaymentID: order.PaymentID, CardID: card.ID, ChallengeID: challenge.ID, Channel: payment.HGMLCCard, AttemptID: attempt, PIN: pin}
	target, err := hgSimReadPayment(ctx, store.db, actor.user, order.PaymentID)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := store.hgPrepareSimPIN(ctx, actor, input, target)
	if err != nil {
		t.Fatal(err)
	}
	return input, proof
}

func TestHGSimPaymentAtomicMySQL(t *testing.T) {
	db, ctx := hgSimTestDB(t, hgSimSchemaVersion)
	address := os.Getenv("MLC_COMMERCE_TEST_REDIS_ADDR")
	host, port, err := net.SplitHostPort(address)
	if err != nil || host != "127.0.0.1" || port == "6379" {
		t.Skip("付款验收要求独占 Redis")
	}
	hgCheckPaymentAtomicity(t, ctx, db, redis.Options{Addr: address, DB: 9})
}

// hgCheckPaymentAtomicity 在专用测试表验证扣款、关单、余额竞争及限流连接恢复。
func hgCheckPaymentAtomicity(t *testing.T, ctx context.Context, db *sql.DB, options redis.Options) {
	t.Helper()
	client := redis.NewClient(&options)
	t.Cleanup(func() { _ = client.Close() })
	store := hgSimTestStore(t, db, ctx)
	store.pin = &hgSimPINSecurity{pepper: bytes.Repeat([]byte{8}, 32), redis: client, limit: semaphore.NewWeighted(4)}
	product, sku, _, seller := hgSimFixtureCatalog(t, ctx, db, 4)
	hgSimExecFixture(t, ctx, db, q.HGCommerceOfferInsertSQL, product, "BLACK", 599900, nil, false)
	buyer := hgSimFixtureBuyer(t, ctx, db)
	actor := hgSimActor{user: buyer, session: util.GenerateBusinessID("SIMSESSION")}
	card, err := store.HGActivateSimCard(ctx, buyer)
	if err != nil {
		t.Fatal(err)
	}
	const pin = "271828" // 独占测试的随机化账号使用的模拟 PIN，不是默认值。
	salt, digest, err := store.pin.hgNewHash(pin)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.hgTransact(ctx, func(tx *sql.Tx) error { return hgSimStorePIN(ctx, tx, buyer, salt, digest, false) }); err != nil {
		t.Fatal(err)
	}
	order := hgSimFixtureOrder(t, ctx, store, buyer, product, sku)
	input, proof := hgSimFixturePayment(t, ctx, store, actor, order, card, pin)
	failedCommit := errors.New("提交前故障")
	err = store.hgTransact(ctx, func(tx *sql.Tx) error {
		row, err := hgSimLockOrder(ctx, tx, buyer, order.OrderID)
		if err != nil {
			return err
		}
		if _, err = hgSimPayFromCard(ctx, tx, row, card.ID); err != nil {
			return err
		}
		return failedCommit
	})
	if !errors.Is(err, failedCommit) {
		t.Fatalf("预期提交前故障回滚：%v", err)
	}
	before, err := store.HGSimCard(ctx, buyer)
	if err != nil || before.BalanceMinor != 5000000 {
		t.Fatalf("提交前故障未回滚扣款：%d %v", before.BalanceMinor, err)
	}
	begin := make(chan struct{})
	var running sync.WaitGroup
	failures := make(chan error, 100)
	for range 100 {
		running.Add(1)
		go func() {
			defer running.Done()
			<-begin
			if err := store.hgCommitSimPayment(ctx, actor, input, order.OrderID, proof); err != nil {
				failures <- err
			}
		}()
	}
	close(begin)
	running.Wait()
	close(failures)
	if err := <-failures; err != nil {
		t.Fatal(err)
	}
	cardAfter, err := store.HGSimCard(ctx, buyer)
	if err != nil || cardAfter.BalanceMinor != 4400100 {
		t.Fatalf("100 个同尝试只应扣除 599900 分，余额=%d 错误=%v", cardAfter.BalanceMinor, err)
	}
	var ledgerLines int
	var netMinor int64
	if err = db.QueryRowContext(ctx, q.HGSimFixtureOrderPaymentSumSQL, order.PaymentID).Scan(&ledgerLines, &netMinor); err != nil || ledgerLines != 2 || netMinor != 0 {
		t.Fatalf("重复支付账本不平：条数=%d 净额=%d 错误=%v", ledgerLines, netMinor, err)
	}
	attempt, err := store.hgSimAttemptView(ctx, buyer, order.PaymentID, input.AttemptID)
	if err != nil || attempt.Status != "SUCCEEDED" || attempt.Payment != trade.HGSimPaid {
		t.Fatalf("订单结果未知后应能够查询原尝试：%+v %v", attempt, err)
	}
	// 重装仓储模拟丢失客户端响应后的恢复，重放必须先命中已持久化结果。
	restarted := &HGSimTradeStore{db: db}
	recovered, err := restarted.hgConfirmSimPayment(ctx, actor, input)
	if err != nil || recovered.Status != trade.HGSimPaid || recovered.Channel != payment.HGMLCCard {
		t.Fatal("断线重试未恢复原付款", err)
	}
	if _, err = restarted.hgConfirmSimPayment(ctx, hgSimActor{user: buyer, session: util.GenerateBusinessID("OTHER")}, input); hgerrors.Resolve(err).Code != hgerrors.HGPaymentIdempotencyConflict {
		t.Fatal("跨会话重放付款应拒绝", err)
	}
	view, err := store.HGSimOrder(ctx, buyer, order.OrderID)
	if err != nil || view.Status != trade.HGSimPaid || view.FulfillmentStatus != trade.HGSimWaitPack || view.Version != 2 {
		t.Fatalf("扣款、履约及权威订单不一致：%+v %v", view, err)
	}
	if _, err = store.HGCancelSimOrder(ctx, buyer, order.OrderID); hgerrors.Resolve(err).Code != hgerrors.HGMallOrderStatusConflict {
		t.Fatalf("已付订单不能释放库存：%v", err)
	}

	raceOrder := hgSimFixtureOrder(t, ctx, store, buyer, product, sku)
	raceInput, raceProof := hgSimFixturePayment(t, ctx, store, actor, raceOrder, card, pin)
	start := make(chan struct{})
	paid := make(chan error, 1)
	closed := make(chan error, 1)
	go func() { <-start; paid <- store.hgCommitSimPayment(ctx, actor, raceInput, raceOrder.OrderID, raceProof) }()
	go func() { <-start; _, err := store.HGCancelSimOrder(ctx, buyer, raceOrder.OrderID); closed <- err }()
	close(start)
	payErr, closeErr := <-paid, <-closed
	if (payErr == nil) == (closeErr == nil) {
		t.Fatalf("付款与关单必须有且仅一个成功：%v %v", payErr, closeErr)
	}
	stock, err := HGNewOrderStore(db).HGStock(ctx, seller, product, "BLACK")
	wantSold := int64(1)
	if payErr == nil {
		wantSold++
	}
	if err != nil || stock.Sold != wantSold || stock.Reserved != 0 || stock.Available+stock.Sold != 4 {
		t.Fatalf("付款关闭竞态破坏库存：%+v %v", stock, err)
	}
	hgSimExecFixture(t, ctx, db, q.HGCommerceOfferUpdateSQL, 3000000, nil, false, product, "BLACK", 1)
	one := hgSimFixtureOrder(t, ctx, store, buyer, product, sku)
	two := hgSimFixtureOrder(t, ctx, store, buyer, product, sku)
	firstInput, firstProof := hgSimFixturePayment(t, ctx, store, actor, one, card, pin)
	secondInput, secondProof := hgSimFixturePayment(t, ctx, store, actor, two, card, pin)
	start = make(chan struct{})
	first, second := make(chan error, 1), make(chan error, 1)
	go func() { <-start; first <- store.hgCommitSimPayment(ctx, actor, firstInput, one.OrderID, firstProof) }()
	go func() { <-start; second <- store.hgCommitSimPayment(ctx, actor, secondInput, two.OrderID, secondProof) }()
	close(start)
	a, b := <-first, <-second
	if a == nil {
		a, b = b, a
	}
	if b != nil || hgerrors.Resolve(a).Code != hgerrors.HGPaymentBalanceInsufficient {
		t.Fatalf("两单竞争同卡只能有一单扣款：%v %v", a, b)
	}
	// 通过权威状态识别落败订单，模拟到期后由后台按同一关闭命令释放库存。
	unpaid := one
	status, err := store.hgSimPaymentView(ctx, buyer, one.PaymentID)
	if err != nil {
		t.Fatal(err)
	}
	if status.Status == trade.HGSimPaid {
		unpaid = two
	}
	hgSimExecFixture(t, ctx, db, q.HGSimFixtureExpirePaymentSQL, unpaid.PaymentID)
	if err = store.hgCloseSimOrder(ctx, "", unpaid.OrderID, true); err != nil {
		t.Fatal(err)
	}
	expired, err := store.HGSimOrder(ctx, buyer, unpaid.OrderID)
	if err != nil || expired.Status != trade.HGSimClosed || expired.CloseReason != "EXPIRED" {
		t.Fatalf("超时单未按权威状态关闭：%+v %v", expired, err)
	}

	// 用独立的低价 SKU 验证 Redis 重连，不改变前面的同尝试和跨单竞态。
	recoveryProduct, recoverySKU, _, _ := hgSimFixtureCatalog(t, ctx, db, 1)
	recovery := hgSimFixtureOrder(t, ctx, store, buyer, recoveryProduct, recoverySKU)
	recoveryInput, _ := hgSimFixturePayment(t, ctx, store, actor, recovery, card, pin)
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.hgConfirmSimPayment(ctx, actor, recoveryInput); hgerrors.Resolve(err).Code != hgerrors.HGCommonUnavailable {
		t.Fatalf("Redis 不可用时不得扣款：%v", err)
	}
	if _, err := store.hgSimAttemptView(ctx, buyer, recovery.PaymentID, recoveryInput.AttemptID); hgerrors.Resolve(err).Code != hgerrors.HGCommonNotFound {
		t.Fatalf("保护设施不可用时不应持久化付款尝试：%v", err)
	}
	reconnected := redis.NewClient(&options)
	t.Cleanup(func() { _ = reconnected.Close() })
	store.pin.redis = reconnected
	if result, err := store.hgConfirmSimPayment(ctx, actor, recoveryInput); err != nil || result.Status != trade.HGSimPaid {
		t.Fatalf("Redis 恢复后原挑战应成功扣款：%s %v", result.Status, err)
	}
	if err = db.QueryRowContext(ctx, q.HGSimFixtureOrderPaymentSumSQL, recovery.PaymentID).Scan(&ledgerLines, &netMinor); err != nil || ledgerLines != 2 || netMinor != 0 {
		t.Fatalf("恢复路径的复式分录不符：%d/%d %v", ledgerLines, netMinor, err)
	}
}
