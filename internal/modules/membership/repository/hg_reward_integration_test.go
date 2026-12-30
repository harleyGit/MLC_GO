package repository

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"MLC_GO/internal/modules/membership/model"
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"github.com/go-sql-driver/mysql"
)

const hgTestMembershipTopic = "mlc.membership.fixture.v1"

// hgIsolatedMemberDB 只接受本轮独立档案目录的 Unix socket，夹具随独立数据目录清理。
func hgIsolatedMemberDB(t *testing.T) (*sql.DB, context.Context) {
	t.Helper()
	socket := os.Getenv("MLC_MEMBERSHIP_TEST_SOCKET")
	if socket == "" {
		t.Skip("需要指定本地独立 MySQL 验收 socket")
	}
	resolved, err := filepath.EvalSymlinks(socket)
	if err != nil || filepath.Base(resolved) != "m.sock" || !strings.HasPrefix(filepath.Base(filepath.Dir(resolved)), "mlc-membership.") {
		t.Fatal("仅支持专用隔离验收目录中的 MySQL socket")
	}
	dsn := mysql.Config{User: "root", Net: "unix", Addr: resolved, DBName: "HG_MLC_DB", ParseTime: true, Loc: time.UTC}
	db, err := sql.Open("mysql", dsn.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(24)
	db.SetMaxIdleConns(12)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	var isolated bool
	if err := db.QueryRowContext(ctx, q.HGMembershipFixtureIsolatedSQL, filepath.Join(filepath.Dir(resolved), "mysql")+"/").Scan(&isolated); err != nil || !isolated {
		t.Fatal("未确认独立 MySQL 数据目录、禁用 TCP 和严格 SQL 模式", err)
	}
	return db, ctx
}

func hgNewMemberFixture(t *testing.T, ctx context.Context, db *sql.DB) string {
	t.Helper()
	user := util.GenerateBusinessID("HG_MEMBER_FIXTURE")
	if _, err := db.ExecContext(ctx, q.InsertUserSQL, user, user, nil, nil, "fixture", "fixture"); err != nil {
		t.Fatal(err)
	}
	return user
}

func hgConcurrentRewards(t *testing.T, workers int, call func() (model.HGRewardResult, error)) []model.HGRewardResult {
	t.Helper()
	results := make([]model.HGRewardResult, workers)
	errs := make([]error, workers)
	start := make(chan struct{})
	var group sync.WaitGroup
	for index := range results {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			results[index], errs[index] = call()
		}()
	}
	close(start)
	group.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal("并发处理失败", err)
		}
	}
	return results
}

func hgAssertSameReward(t *testing.T, results []model.HGRewardResult, delta int64) {
	t.Helper()
	var grants int
	for _, result := range results {
		if result.LedgerID == 0 || result.LedgerID != results[0].LedgerID || result.Delta != delta {
			t.Fatalf("同业务请求返回了不同结果：%+v", result)
		}
		if !result.Replay {
			grants++
		}
	}
	if grants != 1 {
		t.Fatalf("权威发放次数为 %d，应为 1", grants)
	}
}

func hgAssertGrowthRows(t *testing.T, ctx context.Context, db *sql.DB, user string, ledgers, inbox, counters, outbox int) {
	t.Helper()
	var actual [4]int
	err := db.QueryRowContext(ctx, q.HGMembershipFixtureCountsSQL, user, user, user, user).Scan(&actual[0], &actual[1], &actual[2], &actual[3])
	want := [4]int{ledgers, inbox, counters, outbox}
	if err != nil || actual != want {
		t.Fatalf("成长流水、Inbox、计数或 Outbox 不一致，得到 %v，期望 %v，错误 %v", actual, want, err)
	}
}

func TestHGMembershipGrowthMySQL(t *testing.T) {
	db, ctx := hgIsolatedMemberDB(t)
	repo := HGNewRepository(db, hgTestMembershipTopic)

	checkinUser := hgNewMemberFixture(t, ctx, db)
	initial, err := repo.HGProfile(ctx, checkinUser)
	if err != nil || initial.Level != 0 || initial.Experience != 0 || initial.Version != 0 {
		t.Fatalf("初始化成长状态错误：%+v %v", initial, err)
	}
	startedAt := time.Now()
	hgAssertSameReward(t, hgConcurrentRewards(t, 100, func() (model.HGRewardResult, error) {
		return repo.HGCheckIn(ctx, checkinUser, time.UTC)
	}), 5)
	t.Logf("100 路并发签到完成，用时 %s", time.Since(startedAt))
	hgAssertGrowthRows(t, ctx, db, checkinUser, 1, 1, 1, 1)

	eventUser := hgNewMemberFixture(t, ctx, db)
	fact := HGRewardFact{UserID: eventUser, EventID: "paid-order-fact", RuleCode: "order_completed", SourceID: "order-1", SourceType: "ORDER", SpendCent: 100000, OccurredAt: time.Now().UTC()}
	startedAt = time.Now()
	hgAssertSameReward(t, hgConcurrentRewards(t, 100, func() (model.HGRewardResult, error) {
		return repo.HGGrantGrowth(ctx, fact, time.UTC)
	}), 100)
	t.Logf("100 路重复成长事件处理完成，用时 %s", time.Since(startedAt))
	profile, err := repo.HGProfile(ctx, eventUser)
	if err != nil || profile.Level != 1 || profile.Experience != 100 || profile.Version != 1 {
		t.Fatalf("达到 LV1 门槛后没有只升级一次：%+v %v", profile, err)
	}
	fact.EventID = "duplicate-business-fact"
	replay, err := repo.HGGrantGrowth(ctx, fact, time.UTC)
	if err != nil || !replay.Replay || replay.Delta != 100 {
		t.Fatalf("更换事件 ID 重放同一订单失败：%+v %v", replay, err)
	}
	fact.SourceID = "order-2"
	if _, err := repo.HGGrantGrowth(ctx, fact, time.UTC); !errors.Is(err, HGErrReplayConflict) {
		t.Fatalf("事件 ID 被接受用于其他订单：%v", err)
	}
	hgAssertGrowthRows(t, ctx, db, eventUser, 1, 2, 1, 1)

	rollback := hgNewMemberFixture(t, ctx, db)
	broken := HGNewRepository(db, strings.Repeat("o", 256))
	if _, err := broken.HGCheckIn(ctx, rollback, time.UTC); err == nil {
		t.Fatal("超过真实 Outbox topic 字段长度时未返回写入失败")
	}
	profile, err = repo.HGProfile(ctx, rollback)
	if err != nil || profile.Version != 0 || profile.Experience != 0 {
		t.Fatalf("Outbox 写入失败后档案未回滚：%+v %v", profile, err)
	}
	hgAssertGrowthRows(t, ctx, db, rollback, 0, 0, 0, 0)
	recovered, err := repo.HGCheckIn(ctx, rollback, time.UTC)
	if err != nil || recovered.Replay || recovered.Delta != 5 {
		t.Fatalf("修复 Outbox 后无法重试同一签到：%+v %v", recovered, err)
	}
}
