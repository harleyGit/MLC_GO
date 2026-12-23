package commerce

import (
	"bytes"
	"context"
	"database/sql"
	"net"
	"os"
	"strconv"
	"testing"
	"time"

	"MLC_GO/internal/modules/trade"
	q "MLC_GO/internal/pkg/mysql/queries"
	"MLC_GO/internal/response/hgerrors"

	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/semaphore"
)

func TestHGSimReconcileHoldsAndResumesMySQL(t *testing.T) {
	db, ctx := hgSimTestDB(t, hgSimSchemaVersion)
	address := os.Getenv("MLC_COMMERCE_TEST_REDIS_ADDR")
	host, port, err := net.SplitHostPort(address)
	if err != nil || host != "127.0.0.1" || port == "" || port == "6379" {
		t.Skip("需要隔离 Redis 为真实付款限流")
	}
	cache := redis.NewClient(&redis.Options{Addr: address, DB: 9})
	t.Cleanup(func() { _ = cache.Close() })
	store := hgSimTestStore(t, db, ctx)
	store.pin = &hgSimPINSecurity{pepper: bytes.Repeat([]byte{9}, 32), redis: cache, limit: semaphore.NewWeighted(4)}
	product, sku, shop, seller := hgSimFixtureCatalog(t, ctx, db, 2)
	buyer := hgSimFixtureBuyer(t, ctx, db)
	order := hgSimFixtureCompleteOrder(t, ctx, store, buyer, seller, shop, product, sku)
	healthy := hgSimFixtureCompleteOrder(t, ctx, store, hgSimFixtureBuyer(t, ctx, db), seller, shop, product, sku)
	hgCheckCase := func(scope, id, reason string, wantOpen bool) {
		t.Helper()
		var got string
		var open bool
		if err := db.QueryRowContext(ctx, q.HGSimFixtureAuditOpenCaseSQL, scope, id).Scan(&got, &open); err != nil || got != reason || open != wantOpen {
			t.Fatalf("工单 %s 应为 %s/%t，实际 %s/%t：%v", scope, reason, wantOpen, got, open, err)
		}
	}
	hgResetCursor := func(scope, key string) {
		t.Helper()
		hgSimExecFixture(t, ctx, db, q.HGSimAuditCursorSaveSQL, key, key, scope)
	}
	hgPage := func(s *HGSimTradeStore, scope string) {
		t.Helper()
		if worked, _, err := s.hgReconcilePage(ctx, scope, true); err != nil || !worked {
			t.Fatalf("对账页 %s 未处理：%v", scope, err)
		}
	}
	// 隔离注入一分担保漂移；其他订单仍完成，重复尝试只保留一张工单。
	hgSimExecFixture(t, ctx, db, q.HGSimFixtureAuditEscrowDeltaSQL, 1, order.OrderID)
	for range 2 {
		if err := store.hgSimSettleOrder(ctx, order.OrderID); hgerrors.Resolve(err).Code != hgerrors.HGMallOrderStatusConflict {
			t.Fatalf("账实不符应停止拨款：%v", err)
		}
	}
	hgCheckCase(hgSimAuditOrder, order.OrderID, "ESCROW_BALANCE", true)
	if err := store.hgSimSettleOrder(ctx, healthy.OrderID); err != nil {
		t.Fatalf("另一个健康订单被异常订单阻塞：%v", err)
	}
	hgSimExecFixture(t, ctx, db, q.HGSimFixtureAuditEscrowDeltaSQL, -1, order.OrderID)
	if err := store.hgSimSettleOrder(ctx, order.OrderID); hgerrors.Resolve(err).Code != hgerrors.HGMallOrderStatusConflict {
		t.Fatalf("工单尚未复核就放款：%v", err)
	}

	// 同范围的另一实例抢不到游标；随后真实 MySQL 复核，清除冻结后只结算一次。
	hgResetCursor(hgSimAuditOrder, order.OrderID[:len(order.OrderID)-1])
	held, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	defer held.Rollback()
	var cursor string
	if err := held.QueryRowContext(ctx, q.HGSimAuditCursorLockSQL, hgSimAuditOrder).Scan(&cursor); err != nil {
		t.Fatal(err)
	}
	if worked, _, err := store.hgReconcilePage(ctx, hgSimAuditOrder, true); err != nil || worked {
		t.Fatalf("另一实例不能抢已认领的页：%t %v", worked, err)
	}
	if err := held.Rollback(); err != nil {
		t.Fatal(err)
	}
	hgPage(store, hgSimAuditOrder)
	hgCheckCase(hgSimAuditOrder, order.OrderID, "ESCROW_BALANCE", false)
	for range 2 {
		if err := store.hgSimSettleOrder(ctx, order.OrderID); err != nil {
			t.Fatal(err)
		}
	}
	final, err := store.HGSimOrder(ctx, buyer, order.OrderID)
	if err != nil || final.SettlementStatus != trade.HGSimSettled {
		t.Fatalf("修复后没有从原结算恢复：%v", err)
	}
	for _, scope := range []string{hgSimAuditAccount, hgSimAuditLedger} {
		hgResetCursor(scope, "")
		hgPage(store, scope)
	}

	var eventRow uint64
	var eventID string
	if err := db.QueryRowContext(ctx, q.HGSimFixtureAuditOutboxFindSQL, order.OrderID).Scan(&eventRow, &eventID); err != nil {
		t.Fatal(err)
	}
	hgSimExecFixture(t, ctx, db, q.HGSimFixtureAuditOutboxPublishedSQL, eventRow, eventID, order.OrderID)
	key := strconv.FormatUint(eventRow, 10)
	before := strconv.FormatUint(eventRow-1, 10)
	hgResetCursor(hgSimAuditEvent, before)
	hgPage(store, hgSimAuditEvent)
	hgCheckCase(hgSimAuditEvent, key, "INBOX_LAG", true)
	// 只验证 Outbox/Inbox 缺口的核对与恢复；真实 Kafka 投递、接管与 Centrifugo 由投影集成覆盖。
	if err := store.hgTransact(ctx, func(tx *sql.Tx) error {
		_, err := hgSimClaimInbox(ctx, tx, hgSimProjectionConsumer, eventID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	hgResetCursor(hgSimAuditEvent, before)
	hgPage(store, hgSimAuditEvent)
	hgCheckCase(hgSimAuditEvent, key, "INBOX_LAG", false)

	// 模拟工作者失去数据库连接，失败不能掩盖为无异常，也不能推进游标。
	down, err := sql.Open("mysql", "")
	if err != nil {
		t.Fatal(err)
	}
	_ = down.Close()
	hgResetCursor(hgSimAuditEvent, before)
	if worked, _, err := (&HGSimTradeStore{db: down}).hgReconcilePage(context.Background(), hgSimAuditEvent, true); worked || err == nil {
		t.Fatal("连接池故障丢失重试信号")
	}
	hgPage(store, hgSimAuditEvent)

	// 用实际工作进程处理一页，再验证导出的指标来自真实采样、且标签没有业务主键。
	worker := HGStartSimReconcileWorker(store, true)
	defer worker.Close()
	deadline, stop := context.WithTimeout(ctx, 6*time.Second)
	defer stop()
	probe := time.NewTicker(100 * time.Millisecond)
	defer probe.Stop()
	for store.reconcileMetrics[0].ok.Load() == 0 {
		select {
		case <-deadline.Done():
			t.Fatal("对账工作进程未提交第一页")
		case <-probe.C:
		}
	}
	var metrics bytes.Buffer
	store.HGWriteSimReconcileMetrics(&metrics)
	if !bytes.Contains(metrics.Bytes(), []byte(`mlc_sim_reconcile_pages_total{scope="ORDER"} 1`)) ||
		bytes.Contains(metrics.Bytes(), []byte(order.OrderID)) {
		t.Fatal("管理指标未按固定范围暴露本次对账结果")
	}
}
