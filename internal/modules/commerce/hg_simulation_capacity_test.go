package commerce

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"MLC_GO/internal/modules/trade"
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"MLC_GO/internal/response/hgerrors"

	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/semaphore"
)

// TestHGSimCapacityBaselineMySQL 测量隔离小规模服务层基线，覆盖真实事务、KDF 限流和索引分页。
// 使用真实虚拟卡账户/订单，显式开关限制数据生成；测时不包含 HTTP/JWT、浏览器或投影延迟。
func TestHGSimCapacityBaselineMySQL(t *testing.T) {
	if os.Getenv("MLC_SIM_TRADE_CAPACITY") != "1" {
		t.Skip("只有显式隔离容量任务允许生成订单")
	}
	db, initial := hgSimTestDB(t, hgSimSchemaVersion)
	store := hgSimTestStore(t, db, initial)
	ctx, stop := context.WithTimeout(context.Background(), 100*time.Second)
	defer stop()

	type hgCatalog struct {
		product string // 隔离库存的权威商品 ID。
		sku     string // 单规格的已发布 SKU ID。
		shop    string // 用于商家分页计划的已审核店铺。
		seller  string // 当前店铺的真实所有人。
	}
	catalog := make([]hgCatalog, 12)
	for i := range catalog {
		catalog[i].product, catalog[i].sku, catalog[i].shop, catalog[i].seller = hgSimFixtureCatalog(t, ctx, db, 1200)
	}
	type hgShopper struct {
		buyer   string // 隔离建单用户。
		address string // 独立收货夹具业务 ID，无真实个人信息。
		card    string // 付款样本开出的虚拟卡；链路准备之前为空。
	}
	shoppers := make([]hgShopper, 24)
	for i := range shoppers {
		shoppers[i].buyer = hgSimFixtureBuyer(t, ctx, db)
		shoppers[i].address = hgSimFixtureAddress(t, ctx, db, shoppers[i].buyer)
	}
	makeOrder := func(person hgShopper, item hgCatalog) (trade.HGSimOrderView, error) {
		quote, err := store.HGQuoteSimOrder(ctx, person.buyer, trade.HGSimQuoteInput{ProductID: item.product,
			SKUID: item.sku, AddressID: person.address, Quantity: 1})
		if err != nil {
			return trade.HGSimOrderView{}, err
		}
		return store.HGCreateSimOrder(ctx, person.buyer, trade.HGSimCreateInput{QuoteID: quote.ID, RequestID: util.GenerateBusinessID("CAPREQ")})
	}
	for _, workers := range []int{1, 8, 32} {
		hgSimMeasureCapacity(t, ctx, db, "报价+建单", workers, 480, 0, 0, func(index int) error {
			_, err := makeOrder(shoppers[index%len(shoppers)], catalog[index%len(catalog)])
			return err
		})
	}
	for _, item := range catalog {
		stock, err := HGNewOrderStore(db).HGStock(ctx, item.seller, item.product, "BLACK")
		if err != nil || stock.Available != 1080 || stock.Reserved != 120 || stock.Sold != 0 {
			t.Fatalf("阶梯建单后库存不守恒：%+v %v", stock, err)
		}
	}
	// 真实 60 笔本人历史为深页测试提供第二页；压测批次只写一次，不靠伪造已支付记录。
	firstBuyer := shoppers[0]
	first, err := store.hgSimOrders(ctx, firstBuyer.buyer, "", "", "")
	if err != nil || len(first.Items) != 50 || first.NextCursor == "" {
		t.Fatalf("真实订单分页未覆盖边界：%v", err)
	}
	second, err := store.hgSimOrders(ctx, firstBuyer.buyer, "", first.NextCursor, "")
	if err != nil || len(second.Items) != 10 || second.NextCursor != "" || first.Items[49].OrderID == second.Items[0].OrderID {
		t.Fatalf("第二页缺单或重复：%d %v", len(second.Items), err)
	}
	hgSimMeasureCapacity(t, ctx, db, "本人第二页", 8, 1200, 0, 0, func(index int) error {
		_, err := store.hgSimOrders(ctx, firstBuyer.buyer, "", first.NextCursor, "")
		return err
	})
	hgSimMeasureCapacity(t, ctx, db, "稳态混合读写", 8, 800, 100*time.Millisecond, 0, func(index int) error {
		if index%5 == 0 {
			_, err := makeOrder(shoppers[index%len(shoppers)], catalog[index%len(catalog)])
			return err
		}
		_, err := store.hgSimOrders(ctx, firstBuyer.buyer, "", first.NextCursor, "")
		return err
	})

	address := os.Getenv("MLC_COMMERCE_TEST_REDIS_ADDR")
	host, port, err := net.SplitHostPort(address)
	if err != nil || host != "127.0.0.1" || port == "" || port == "6379" {
		t.Fatal("付款容量验收必须提供独占 Redis")
	}
	cache := redis.NewClient(&redis.Options{Addr: address, DB: 9})
	defer cache.Close()
	store.pin = &hgSimPINSecurity{pepper: bytes.Repeat([]byte{9}, 32), redis: cache, limit: semaphore.NewWeighted(4)}
	const pin = "314159" // 只用于本容量夹具；生成盐和凭证不计入付款样本的计时。
	for i := range shoppers {
		person := &shoppers[i]
		card, err := store.HGActivateSimCard(ctx, person.buyer)
		if err != nil {
			t.Fatal(err)
		}
		person.card = card.ID
		salt, digest, err := store.pin.hgNewHash(pin)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.hgTransact(ctx, func(tx *sql.Tx) error { return hgSimStorePIN(ctx, tx, person.buyer, salt, digest, false) }); err != nil {
			t.Fatal(err)
		}
	}
	item := catalog[0] // 使用同一店铺的真实付款覆盖完整第二页。
	for _, workers := range []int{1, 4, 16} {
		inputs := make([]hgSimConfirmInput, len(shoppers))
		actors := make([]hgSimActor, len(shoppers))
		for i, person := range shoppers {
			order, err := makeOrder(person, item)
			if err != nil {
				t.Fatal(err)
			}
			actors[i] = hgSimActor{user: person.buyer, session: util.GenerateBusinessID("CAPSESSION")}
			challenge, err := store.hgCreateSimChallenge(ctx, actors[i], hgSimChallengeInput{PaymentID: order.PaymentID, CardID: person.card})
			if err != nil {
				t.Fatal(err)
			}
			inputs[i] = hgSimConfirmInput{PaymentID: order.PaymentID, CardID: person.card, ChallengeID: challenge.ID,
				AttemptID: util.GenerateBusinessID("CAPATTEMPT"), PIN: pin}
		}
		expectedRejection := hgerrors.Code(0)
		if workers > 4 {
			expectedRejection = hgerrors.HGCommonRateLimited // KDF 并发上限达到时快速拒绝，不能算作已付款。
		}
		hgSimMeasureCapacity(t, ctx, db, "虚拟卡确认", workers, len(shoppers), 0, expectedRejection, func(index int) error {
			view, err := store.hgConfirmSimPayment(ctx, actors[index], inputs[index])
			if err == nil && view.Status != trade.HGSimPaid {
				return fmt.Errorf("非权威付款结果：%s", view.Status)
			}
			return err
		})
		for i, input := range inputs {
			view, err := store.hgSimPaymentView(ctx, shoppers[i].buyer, input.PaymentID)
			if err != nil {
				t.Fatal(err)
			}
			var lines, balance int
			if view.Status == trade.HGSimReady && expectedRejection != 0 {
				if err := db.QueryRowContext(ctx, q.HGSimFixtureOrderPaymentSumSQL, input.PaymentID).Scan(&lines, &balance); err != nil || lines != 0 || balance != 0 {
					t.Fatalf("限流响应后不应有付款分录：%d %d %v", lines, balance, err)
				}
				// 限流后按原挑战和尝试重试；这部分不计入吞吐样本。
				view, err = store.hgConfirmSimPayment(ctx, actors[i], input)
				if err != nil {
					t.Fatalf("限流后原付款未恢复：%v", err)
				}
			}
			if err = db.QueryRowContext(ctx, q.HGSimFixtureOrderPaymentSumSQL, input.PaymentID).Scan(&lines, &balance); err != nil ||
				view.Status != trade.HGSimPaid || lines != 2 || balance != 0 {
				t.Fatalf("付款分录或拒绝后状态不守恒：%s %d %d %v", view.Status, lines, balance, err)
			}
		}
	}
	if err := store.shopIAM.EnsureMerchant(ctx, item.seller, item.shop); err != nil {
		t.Fatal(err)
	}
	list, err := store.hgSimMerchantOrders(ctx, store.shopIAM, item.seller, item.shop, "", "", "")
	if err != nil || len(list.Items) != 50 || list.NextCursor == "" {
		t.Fatalf("同店已付款列表未覆盖下一页：第一页 %d，%v", len(list.Items), err)
	}
	lastPage, err := store.hgSimMerchantOrders(ctx, store.shopIAM, item.seller, item.shop, "", list.NextCursor, "")
	if err != nil || len(lastPage.Items) != 3*len(shoppers)-50 || lastPage.NextCursor != "" ||
		list.Items[49].OrderID <= lastPage.Items[0].OrderID {
		t.Fatalf("同店已付款列表存在遗漏或重复：第二页 %d，%v", len(lastPage.Items), err)
	}
	hgSimCapacityPlan(t, ctx, db, "本人列表", q.HGSimFixtureBuyerPagePlanSQL, "idx_commerce_buyer_mode_cursor",
		firstBuyer.buyer, firstBuyer.buyer, ^uint64(0))
	hgSimCapacityPlan(t, ctx, db, "本店已付列表", q.HGSimFixtureShopPagePlanSQL, "idx_commerce_sim_active_shop",
		item.shop, "~", item.shop)
}

func hgSimMeasureCapacity(t *testing.T, ctx context.Context, db *sql.DB, name string, concurrency, samples int,
	pace time.Duration, admittedRejection hgerrors.Code, run func(int) error) {
	t.Helper()
	before := db.Stats()
	dbBefore := hgSimCapacityCounters(t, ctx, db)
	times := make([]time.Duration, samples) // 同阶段全样本，使用隔离环境小固定上限。
	errorsBySample := make([]error, samples)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for offset := range concurrency {
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-start
			var arrivals <-chan time.Time // 非零时固定每工作者的目标到达间隔，记录真实完成速率。
			if pace > 0 {
				ticker := time.NewTicker(pace)
				defer ticker.Stop()
				arrivals = ticker.C
			}
			for index := offset; index < samples; index += concurrency {
				if arrivals != nil {
					select {
					case <-arrivals:
					case <-ctx.Done():
						errorsBySample[index] = ctx.Err()
						return
					}
				}
				begin := time.Now()
				errorsBySample[index] = run(index)
				times[index] = time.Since(begin)
			}
		}()
	}
	begin := time.Now()
	close(start)
	workers.Wait()
	elapsed := time.Since(begin)
	after := db.Stats()
	dbAfter := hgSimCapacityCounters(t, ctx, db)
	var rejected int
	for _, err := range errorsBySample {
		if err == nil {
			continue
		}
		if admittedRejection == 0 || hgerrors.Resolve(err).Code != admittedRejection {
			t.Fatalf("%s 并发 %d 出现非预期错误：%v", name, concurrency, err)
		}
		rejected++
	}
	slices.Sort(times)
	t.Logf("%s 并发=%d 样本=%d 时长=%s 处理=%.1f/s 成功=%d 限流=%d 非预期错误=0 p95=%s p99=%s 提交=%d 行锁等待=%d 连接池等待=%d/%s",
		name, concurrency, samples, elapsed.Round(time.Millisecond), float64(samples)/elapsed.Seconds(), samples-rejected, rejected,
		times[(samples*95+99)/100-1].Round(time.Microsecond), times[(samples*99+99)/100-1].Round(time.Microsecond),
		dbAfter["Com_commit"]-dbBefore["Com_commit"], dbAfter["Innodb_row_lock_waits"]-dbBefore["Innodb_row_lock_waits"],
		after.WaitCount-before.WaitCount, after.WaitDuration-before.WaitDuration)
}

func hgSimCapacityCounters(t *testing.T, ctx context.Context, db *sql.DB) map[string]uint64 {
	t.Helper()
	rows, err := db.QueryContext(ctx, q.HGSimFixtureCapacityCountersSQL)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	result := make(map[string]uint64, 2)
	for rows.Next() {
		var name string
		var value uint64
		if err := rows.Scan(&name, &value); err != nil {
			t.Fatal(err)
		}
		result[name] = value
	}
	if rows.Err() != nil || len(result) != 2 {
		t.Fatalf("隔离 MySQL 指标不全：%v", rows.Err())
	}
	return result
}

func hgSimCapacityPlan(t *testing.T, ctx context.Context, db *sql.DB, name, query, index string, args ...any) {
	t.Helper()
	var plan string
	if err := db.QueryRowContext(ctx, query, args...).Scan(&plan); err != nil {
		t.Fatalf("%s 执行计划不可用：%v", name, err)
	}
	if !strings.Contains(plan, index) || !strings.Contains(plan, "Limit: 51 row(s)") ||
		strings.Contains(plan, "Index lookup on f using idx_commerce_sim_fulfillment_shop") {
		t.Fatalf("%s 联查应由 %s 的限页范围驱动：\n%s", name, index, plan)
	}
	t.Logf("%s 实际执行计划：\n%s", name, plan)
}
