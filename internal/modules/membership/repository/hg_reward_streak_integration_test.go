package repository

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"MLC_GO/internal/modules/membership/model"
)

// hgSetSessionClock 在连接池唯一连接上设置 MySQL 会话时钟；断言返回的业务日确认时钟确实生效。
func hgSetSessionClock(t *testing.T, ctx context.Context, db *sql.DB, local string, zone *time.Location) {
	t.Helper()
	parsed, err := time.ParseInLocation(time.DateTime, local, zone)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, "SET SESSION timestamp = ?", parsed.Unix()); err != nil {
		_ = conn.Close()
		t.Fatal(err)
	}
	// 释放回连接池，后续串行查询复用同一会话时钟。
	_ = conn.Close()
}

func hgCheckInAt(t *testing.T, ctx context.Context, db *sql.DB, repo *HGRepository, user string, local string, zone *time.Location) model.HGRewardResult {
	t.Helper()
	hgSetSessionClock(t, ctx, db, local, zone)
	wantDay, err := time.ParseInLocation(time.DateTime, local, zone)
	if err != nil {
		t.Fatal(err)
	}
	result, err := repo.HGCheckIn(ctx, user, zone)
	if err != nil {
		t.Fatalf("签到 %s 失败：%v", local, err)
	}
	if got := result.Day; got != wantDay.Format(time.DateOnly) {
		t.Fatalf("会话时钟未生效或业务日错误：得到 %s，期望 %s", got, wantDay.Format(time.DateOnly))
	}
	return result
}

func TestHGMembershipStreakMySQL(t *testing.T) {
	db, ctx := hgIsolatedMemberDB(t)
	repo := HGNewRepository(db, hgTestMembershipTopic)
	zone, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}

	// 跨 UTC 自然日但按 Asia/Shanghai 属同一业务日，验证业务时区口径。
	user := hgNewMemberFixture(t, ctx, db)
	labels := []string{
		"2025-03-01 00:15:00", "2025-03-02 23:50:00", "2025-03-03 08:00:00", "2025-03-04 12:00:00",
		"2025-03-05 12:00:00", "2025-03-06 12:00:00", "2025-03-07 00:05:00",
	}
	var seventh model.HGRewardResult
	for index, label := range labels {
		result := hgCheckInAt(t, ctx, db, repo, user, label, zone)
		if result.Delta != 5 || result.LedgerID == 0 || result.Replay || result.StreakDays != uint32(index+1) {
			t.Fatalf("第 %d 天签到结果错误：%+v", index+1, result)
		}
		if index < 6 && (result.StreakDelta != 0 || result.StreakLedger != 0) {
			t.Fatalf("未满七天提前发放周期奖励：%+v", result)
		}
		if index == 6 {
			seventh = result
		}
	}
	if seventh.StreakDelta != 20 || seventh.StreakLedger == 0 || seventh.StreakLedger == seventh.LedgerID ||
		seventh.Profile.Experience != 55 || seventh.Profile.Version != 8 {
		t.Fatalf("第七天未在同一事务发放 20 EXP 周期奖励：%+v", seventh)
	}

	// 同日重复签到回放原事实，不再次发周期奖励。
	replay := hgCheckInAt(t, ctx, db, repo, user, "2025-03-07 21:30:00", zone)
	if !replay.Replay || replay.LedgerID != seventh.LedgerID || replay.Delta != 5 ||
		replay.StreakDays != 7 || replay.StreakDelta != 20 || replay.StreakLedger != seventh.StreakLedger ||
		replay.Profile.Experience != 55 {
		t.Fatalf("第七天回放未读取原事实或重复发放：%+v", replay)
	}
	next := hgCheckInAt(t, ctx, db, repo, user, "2025-03-08 00:10:00", zone)
	if next.StreakDays != 1 || next.StreakDelta != 0 || next.Profile.Experience != 60 {
		t.Fatalf("周期完成后第八天未开启新周期：%+v", next)
	}

	// 任务列表只返回已接入的签到任务，且反映真实进度。
	hgSetSessionClock(t, ctx, db, "2025-03-08 09:00:00", zone)
	tasks, err := repo.HGTasks(ctx, user, zone)
	if err != nil || len(tasks) != 2 {
		t.Fatalf("本人任务查询结果异常：%v %+v", err, tasks)
	}
	if tasks[0].RuleCode != model.HGCheckInRule || !tasks[0].CompletedToday || tasks[0].EarnedEXP != 5 || tasks[0].RewardEXP != 5 {
		t.Fatalf("每日签到任务状态错误：%+v", tasks[0])
	}
	if tasks[1].RuleCode != model.HGStreakCheckInRule || tasks[1].Current != 1 || tasks[1].Target != 7 || tasks[1].CompletedToday {
		t.Fatalf("连续签到任务状态错误：%+v", tasks[1])
	}
	for _, task := range tasks {
		if task.RuleCode == "profile_complete" || task.RuleCode == "video_watch" || task.RuleCode == "order_completed" ||
			task.RuleCode == "activity_completed" {
			t.Fatalf("返回了未接入来源的任务：%+v", task)
		}
	}

	// 漏签一天后连续链重置为 1，需重新满 7 个有效日才发第二次周期奖励。
	gapUser := hgNewMemberFixture(t, ctx, db)
	hgCheckInAt(t, ctx, db, repo, gapUser, "2025-03-01 10:00:00", zone)
	hgCheckInAt(t, ctx, db, repo, gapUser, "2025-03-02 10:00:00", zone)
	afterGap := hgCheckInAt(t, ctx, db, repo, gapUser, "2025-03-04 10:00:00", zone)
	if afterGap.StreakDays != 1 || afterGap.StreakDelta != 0 {
		t.Fatalf("漏签一天未重置连续天数：%+v", afterGap)
	}
	for dayNumber := 5; dayNumber <= 9; dayNumber++ {
		label := time.Date(2025, 3, dayNumber, 10, 0, 0, 0, zone).Format(time.DateTime)
		result := hgCheckInAt(t, ctx, db, repo, gapUser, label, zone)
		if result.StreakDelta != 0 {
			t.Fatalf("漏签后未满七天提前发放：%+v", result)
		}
	}
	afterSeventh := hgCheckInAt(t, ctx, db, repo, gapUser, "2025-03-10 10:00:00", zone)
	if afterSeventh.StreakDays != 7 || afterSeventh.StreakDelta != 20 {
		t.Fatalf("重新连续七天后未发放周期奖励：%+v", afterSeventh)
	}

	// 周期第七天 Outbox 写入失败时，每日签到与周期奖励同事务回滚，恢复后仍能完成第七天。
	rollbackUser := hgNewMemberFixture(t, ctx, db)
	for dayNumber := 1; dayNumber <= 6; dayNumber++ {
		label := time.Date(2025, 3, dayNumber, 10, 0, 0, 0, zone).Format(time.DateTime)
		hgCheckInAt(t, ctx, db, repo, rollbackUser, label, zone)
	}
	broken := HGNewRepository(db, strings.Repeat("o", 256))
	hgSetSessionClock(t, ctx, db, "2025-03-07 10:00:00", zone)
	if _, err := broken.HGCheckIn(ctx, rollbackUser, zone); err == nil {
		t.Fatal("第七天 Outbox 失败未回滚事务")
	}
	profile, err := repo.HGProfile(ctx, rollbackUser)
	if err != nil || profile.Experience != 30 || profile.Version != 6 {
		t.Fatalf("第七天失败后成长快照未回滚：%+v %v", profile, err)
	}
	hgAssertGrowthRows(t, ctx, db, rollbackUser, 6, 6, 6, 6)
	recovered := hgCheckInAt(t, ctx, db, repo, rollbackUser, "2025-03-07 11:00:00", zone)
	if recovered.StreakDays != 7 || recovered.StreakDelta != 20 || recovered.Profile.Experience != 55 {
		t.Fatalf("第七天回滚后重试失败：%+v", recovered)
	}
}

func TestHGStreakTasksDoNotReportFutureDayEarly(t *testing.T) {
	db, ctx := hgIsolatedMemberDB(t)
	repo := HGNewRepository(db, hgTestMembershipTopic)
	zone, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	user := hgNewMemberFixture(t, ctx, db)
	// 签到六天后处于第 7 天早晨（尚未签到），进度必须仍是 6 且未完成今天。
	for day := 1; day <= 6; day++ {
		label := time.Date(2025, 5, day, 10, 0, 0, 0, zone).Format(time.DateTime)
		hgCheckInAt(t, ctx, db, repo, user, label, zone)
	}
	hgSetSessionClock(t, ctx, db, "2025-05-07 08:00:00", zone)
	tasks, err := repo.HGTasks(ctx, user, zone)
	if err != nil || len(tasks) != 2 {
		t.Fatalf("任务读取失败：%+v %v", tasks, err)
	}
	if tasks[1].Current != 6 || tasks[1].CompletedToday || tasks[1].EarnedEXP != 0 {
		t.Fatalf("第七天签到前误报进度：%+v", tasks[1])
	}
	seventh := hgCheckInAt(t, ctx, db, repo, user, "2025-05-07 09:00:00", zone)
	if seventh.StreakDelta != 20 {
		t.Fatalf("第七天签到未发周期奖励：%+v", seventh)
	}
	tasks, err = repo.HGTasks(ctx, user, zone)
	if err != nil || tasks[1].Current != 7 || !tasks[1].CompletedToday || tasks[1].EarnedEXP != 20 {
		t.Fatalf("第七天签到后任务状态错误：%+v %v", tasks[1], err)
	}
}
