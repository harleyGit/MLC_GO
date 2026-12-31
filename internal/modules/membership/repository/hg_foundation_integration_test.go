package repository

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"MLC_GO/internal/modules/membership/model"
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
)

func TestHGMembershipShardGolden(t *testing.T) {
	db := &sql.DB{}
	repo := HGNewRepository(db, "")
	// 使用独立 JavaScript FNV-1a 逐字节计算的固定向量，包含多字节 UTF-8。
	for id, expected := range map[string]uint16{"100086": 678, "会员-001": 335, "A": 716, "alice": 999} {
		got := repo.HGRouteUser(id)
		if got.DB != db || got.Shard != expected || got.RoutingVersion != 1 {
			t.Fatalf("用户 %q 分片映射错误：%+v", id, got)
		}
	}
}

func TestHGMembershipUserTransactionMySQL(t *testing.T) {
	db, ctx := hgIsolatedMemberDB(t)
	repo := HGNewRepository(db, hgTestMembershipTopic)
	user := hgNewMemberFixture(t, ctx, db)
	other := hgNewMemberFixture(t, ctx, db)
	abort := errors.New("插入后中断")
	err := repo.hgWithUserTx(ctx, user, func(tx *sql.Tx, canonical string) error {
		if err := HGInitializeRegistrationProfile(ctx, tx, canonical); err != nil {
			return err
		}
		return abort
	})
	if !errors.Is(err, abort) {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRowContext(ctx, q.HGMembershipFixtureProfileCountSQL, user).Scan(&count); err != nil || count != 0 {
		t.Fatal("失败事务保留了档案", count, err)
	}
	zone, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 31, 23, 59, 59, 999999999, zone)
	repo.clock = func(context.Context, *sql.Tx) (time.Time, error) { return now, nil }
	for _, day := range []string{"2026-12-31", "2027-01-01"} {
		got, err := repo.HGCheckIn(ctx, user, zone)
		if err != nil || got.Day != day || got.Delta != 5 || got.Replay {
			t.Fatalf("签到日界异常：%+v %v", got, err)
		}
		now = now.Add(time.Nanosecond)
	}
	for id, exp := range map[string]uint64{user: 10, other: 0} {
		got, err := repo.HGProfile(ctx, id)
		if err != nil || got.Experience != exp || got.UserID != id {
			t.Fatalf("账户隔离失败：%+v %v", got, err)
		}
	}
}

func TestHGMembershipConsumerIsolationMySQL(t *testing.T) {
	db, ctx := hgIsolatedMemberDB(t)
	repo := HGNewRepository(db, hgTestMembershipTopic)
	user := hgNewMemberFixture(t, ctx, db)
	fact := HGRewardFact{UserID: user, EventID: "shared-event", RuleCode: "video_like", SourceType: "VIDEO", SourceID: "video-1", OccurredAt: time.Now().UTC()}
	if _, err := db.ExecContext(ctx, q.HGMembershipFixtureConsumerSQL, user, fact.EventID); err != nil {
		t.Fatal(err)
	}
	for _, expectedReplay := range []bool{false, true} {
		got, err := repo.HGGrantGrowth(ctx, fact, time.UTC)
		if err != nil || got.Delta != 1 || got.Replay != expectedReplay {
			t.Fatalf("共享事件消费隔离错误：%+v %v", got, err)
		}
	}
	hgAssertGrowthRows(t, ctx, db, user, 1, 2, 1, 1)
}

func TestHGMembershipProfileBackfillMySQL(t *testing.T) {
	db, ctx := hgIsolatedMemberDB(t)
	repo := HGNewRepository(db, hgTestMembershipTopic)
	user := hgNewMemberFixture(t, ctx, db)
	history := hgNewMemberFixture(t, ctx, db)
	job := util.GenerateBusinessID("HG_BACKFILL")
	zone, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.HGCheckIn(ctx, user, zone); err != nil {
		t.Fatal(err)
	}
	before, err := repo.HGProfile(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	// 在独立事务中模拟已失效的断点。档案插入成功后，断点 CAS 必须拒绝本批。
	var historyID uint64
	if err := db.QueryRowContext(ctx, q.HGMembershipFixtureUserIDSQL, history).Scan(&historyID); err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	interrupted := HGProfileBackfillBatch{LastID: historyID - 1, TargetID: historyID}
	if err := hgBackfillProfilesBatch(ctx, tx, job, 1, &interrupted); err == nil || interrupted.Scanned != 1 {
		t.Fatal("缺失断点应拒绝提交", err)
	}
	var inserted int
	if err := tx.QueryRowContext(ctx, q.HGMembershipFixtureProfileCountSQL, history).Scan(&inserted); err != nil || inserted != 1 {
		t.Fatal("未触及档案写入后的失败路径", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, q.HGMembershipFixtureProfileCountSQL, history).Scan(&inserted); err != nil || inserted != 0 {
		t.Fatal("失败批次保留了档案", err)
	}
	first, err := repo.hgBackfillProfiles(ctx, job, 1)
	if err != nil || first.Scanned != 1 || first.LastID >= first.TargetID {
		t.Fatal("首批未保存断点", first, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := repo.hgBackfillProfiles(cancelled, job, 1); !errors.Is(err, context.Canceled) {
		t.Fatal("取消后仍执行回填", err)
	}
	// 新注册与历史账号扫描并发。新用户超出冻结上界，必须由注册事务初始化。
	newUser := util.GenerateBusinessID("HG_REGISTER")
	registered := make(chan error, 1)
	go func() {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			registered <- err
			return
		}
		defer tx.Rollback()
		if _, err = tx.ExecContext(ctx, q.InsertUserSQL, newUser, newUser, nil, nil, "fixture", "fixture"); err == nil {
			err = HGInitializeRegistrationProfile(ctx, tx, newUser)
		}
		if err == nil {
			err = tx.Commit()
		}
		registered <- err
	}()
	last := first
	for last.LastID < last.TargetID {
		next, err := repo.hgBackfillProfiles(ctx, job, 3)
		if err != nil || next.TargetID != first.TargetID || next.LastID <= last.LastID || next.Scanned > 3 {
			t.Fatal("回填水位异常", next, err)
		}
		last = next
	}
	if err := <-registered; err != nil {
		t.Fatal(err)
	}
	replay, err := repo.hgBackfillProfiles(ctx, job, 100)
	if err != nil || replay.Scanned != 0 || replay.LastID != last.TargetID {
		t.Fatal("已完成批次重放异常", replay, err)
	}
	after, err := repo.HGProfile(ctx, user)
	if err != nil || before != after || after.Experience != 5 {
		t.Fatal("回填覆盖已入账档案", before, after, err)
	}
	for _, id := range []string{history, newUser} {
		var count int
		if err := db.QueryRowContext(ctx, q.HGMembershipFixtureProfileCountSQL, id).Scan(&count); err != nil || count != 1 {
			t.Fatal("历史或注册档案缺失或重复", count, err)
		}
	}
	if _, err := model.HGExperienceAfter(after.Experience, -6); err == nil {
		t.Fatal("负余额未拒绝")
	}
}
