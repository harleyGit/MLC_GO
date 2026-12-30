package repository

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	hgevent "MLC_GO/internal/events/membership"
	"MLC_GO/internal/outbox"
	q "MLC_GO/internal/pkg/mysql/queries"
)

func hgCompleteOrderGrowthTx(t *testing.T, ctx context.Context, repo *HGRepository, box *outbox.Repository, zone *time.Location, fact hgevent.HGOrderGrowthChanged) error {
	t.Helper()
	tx, err := repo.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := HGRecordOrderCompletedTx(ctx, tx, box, repo, zone, fact); err != nil {
		return err
	}
	return tx.Commit()
}

func TestHGOrderGrowthMultiOrderTimezoneAndDisabledRuleMySQL(t *testing.T) {
	db, ctx := hgIsolatedMemberDB(t)
	zone, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	repo := HGNewRepository(db, hgTestMembershipTopic)
	box := outbox.NewRepository(db, hgTestMembershipTopic)
	user := hgNewMemberFixture(t, ctx, db)

	// 16:30 UTC 在 Asia/Shanghai 已是次日 00:30，业务日计数必须记在次日而非 UTC 前一日。
	base := time.Date(2026, 4, 1, 16, 30, 0, 0, time.UTC)
	amounts := []uint64{25000, 35000, 200000} // 25 + 35 + 200（日上限 200，第三次只发剩余 140）
	for i, amount := range amounts {
		orderID := fmt.Sprintf("%064x", uint64(time.Now().UnixNano())<<8|uint64(i))
		fact := hgevent.HGOrderGrowthChanged{UserID: user, OrderID: orderID, OrderVersion: 1, CompletedAt: base.Add(time.Duration(i) * time.Minute),
			OccurredAt: base.Add(time.Duration(i) * time.Minute), CompletionCent: amount, NetCent: amount}
		if err := hgCompleteOrderGrowthTx(t, ctx, repo, box, zone, fact); err != nil {
			t.Fatalf("第 %d 笔订单收货成长失败：%v", i+1, err)
		}
	}
	profile, err := repo.HGProfile(ctx, user)
	if err != nil || profile.Experience != 200 {
		t.Fatalf("三笔订单在同一业务日累计上限应为 200：%+v %v", profile, err)
	}
	utcPrevDay, utcDay := base.Add(-6*time.Hour).Format("2006-01-02"), base.Add(8*time.Hour).Format("2006-01-02")
	if utcPrevDay != "2026-04-01" || utcDay != "2026-04-02" {
		t.Fatal("测试时间跨日假设错误")
	}
	var nextDayEXP, prevDayEXP uint64
	_ = db.QueryRowContext(ctx, q.HGMembershipDailyRuleSQL, user, "2026-04-02", "order_completed").Scan(new(uint32), &nextDayEXP)
	_ = db.QueryRowContext(ctx, q.HGMembershipDailyRuleSQL, user, "2026-04-01", "order_completed").Scan(new(uint32), &prevDayEXP)
	if nextDayEXP != 200 || prevDayEXP != 0 {
		t.Fatalf("订单日计数未按会员业务时区归属：4月2日=%d 4月1日=%d", nextDayEXP, prevDayEXP)
	}

	// 最长 64 字符订单号部分退款，冲正 event_id 长度必须落在 VARCHAR(64) 内且幂等。
	longOrder := fmt.Sprintf("L%063d", time.Now().UnixNano())[:64]
	baseTime := time.Date(2026, 4, 3, 2, 0, 0, 0, time.UTC)
	if err := hgCompleteOrderGrowthTx(t, ctx, repo, box, zone, hgevent.HGOrderGrowthChanged{
		UserID: user, OrderID: longOrder, OrderVersion: 1, CompletedAt: baseTime, OccurredAt: baseTime, CompletionCent: 100000, NetCent: 100000,
	}); err != nil {
		t.Fatal(err)
	}
	before, _ := repo.HGProfile(ctx, user)
	for range 2 {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := HGRecordOrderRefundTx(ctx, tx, box, repo, zone, hgevent.HGOrderGrowthChanged{
			UserID: user, OrderID: longOrder, OrderVersion: 2, OccurredAt: baseTime.Add(time.Hour), NetCent: 0,
		}); err != nil {
			tx.Rollback()
			t.Fatalf("长订单号退款回滚：%v", err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	after, _ := repo.HGProfile(ctx, user)
	if before.Experience-after.Experience != 100 {
		t.Fatalf("100000 分退款应撤销 100 EXP，实际差额 %d", before.Experience-after.Experience)
	}

	// 停发未来版本规则时，确认收货和订单成长记录仍提交成功且不发放 EXP。
	futureDay := time.Date(2100, 1, 2, 2, 0, 0, 0, time.UTC)
	// 插入 2099 年生效的停用规则，仅影响 2100 年测试订单，当前日期测试不受影响。
	if _, err := db.ExecContext(ctx, q.HGMembershipFixtureInsertDisabledRuleSQL, time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	disabledUser := hgNewMemberFixture(t, ctx, db)
	if err := hgCompleteOrderGrowthTx(t, ctx, repo, box, zone, hgevent.HGOrderGrowthChanged{
		UserID: disabledUser, OrderID: fmt.Sprintf("D%d", time.Now().UnixNano()), OrderVersion: 1, CompletedAt: futureDay, OccurredAt: futureDay,
		CompletionCent: 50000, NetCent: 50000,
	}); err != nil {
		t.Fatalf("规则停发不应阻断确认收货事务：%v", err)
	}
	disabledProfile, err := repo.HGProfile(ctx, disabledUser)
	if err != nil || disabledProfile.Experience != 0 {
		t.Fatalf("规则停发时不应发放 EXP：%+v %v", disabledProfile, err)
	}

	// 不存在用户成长写入必须映射 HGErrUserNotFound，使消费者按终态进 DLQ。
	_, err = repo.HGGrantGrowth(ctx, HGRewardFact{UserID: "HG_USER_DELETED_MISSING", EventID: "ev-missing-user",
		RuleCode: "video_like", SourceType: "VIDEO", SourceID: "v1", OccurredAt: baseTime}, zone)
	if !errors.Is(err, HGErrUserNotFound) {
		t.Fatalf("注销用户事件未返回 HGErrUserNotFound：%v", err)
	}
}
