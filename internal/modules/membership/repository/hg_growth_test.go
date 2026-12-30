package repository

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"testing"
	"time"

	hgqueries "MLC_GO/internal/pkg/mysql/queries"
	"github.com/DATA-DOG/go-sqlmock"
)

func TestHGMembershipRepositoryReads(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	repo := HGNewRepository(db, "")

	mock.ExpectQuery(regexp.QuoteMeta(hgqueries.HGMembershipLevelsSQL)).WillReturnRows(sqlmock.NewRows(
		[]string{"config_version", "level", "level_name", "minimum_experience"}).
		AddRow(7, 0, "初始", 0).AddRow(7, 1, "一级", 75).AddRow(7, 2, "二级", 200).
		AddRow(7, 3, "三级", 500).AddRow(7, 4, "四级", 1000).AddRow(7, 5, "五级", 3000).AddRow(7, 6, "六级", 6000))
	levels, err := repo.HGLevels(ctx)
	if err != nil || len(levels) != 7 || levels[1].MinimumEXP != 75 || levels[6].Version != 7 {
		t.Fatalf("等级配置未按数据库版本读取：%+v %v", levels, err)
	}
	mock.ExpectQuery(regexp.QuoteMeta(hgqueries.HGMembershipLevelsSQL)).WillReturnRows(sqlmock.NewRows(
		[]string{"config_version", "level", "level_name", "minimum_experience"}).AddRow(8, 0, "初始", 0).AddRow(8, 2, "二级", 100))
	if _, err := repo.HGLevels(ctx); err == nil {
		t.Fatal("不完整的当前配置被接受")
	}

	mock.ExpectQuery(regexp.QuoteMeta(hgqueries.HGMembershipProfileSQL)).WithArgs("HG_TEST_USER").WillReturnRows(sqlmock.NewRows(
		[]string{"user_id", "experience", "level", "level_config_version", "version"}).AddRow("HG_TEST_USER", 0, 0, 7, 0))
	profile, err := repo.HGProfile(ctx, "HG_TEST_USER")
	if err != nil || profile.Level != 0 || profile.Version != 0 || profile.LevelConfigVersion != 7 {
		t.Fatalf("旧用户初始档案错误：%+v %v", profile, err)
	}
	mock.ExpectQuery(regexp.QuoteMeta(hgqueries.HGMembershipProfileSQL)).WithArgs("HG_TEST_MISSING").WillReturnError(sql.ErrNoRows)
	if _, err := repo.HGProfile(ctx, "HG_TEST_MISSING"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("不存在的身份应返回无记录：%v", err)
	}

	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	mock.ExpectQuery(regexp.QuoteMeta(hgqueries.HGMembershipRuleSQL)).WithArgs("daily_checkin", now).
		WillReturnRows(sqlmock.NewRows([]string{"rule_code", "rule_version", "rule_name", "reward_exp", "spend_step_cent", "period_type", "max_daily_count", "max_daily_exp", "enabled"}).
			AddRow("daily_checkin", 2, "每日签到", 0, 0, "DAILY", 1, 5, false))
	rule, err := repo.HGRule(ctx, "daily_checkin", now.In(time.FixedZone("UTC+08", 8*3600)))
	if err != nil || rule.Enabled || rule.Version != 2 {
		t.Fatalf("规则读取未保留停用版本：%+v %v", rule, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHGMembershipExperiencePageCursor(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	repo := HGNewRepository(db, "")
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	columns := []string{"ledger_id", "rule_code", "rule_version", "source_type", "delta", "balance_after", "level_before", "level_after", "occurred_at", "created_at"}
	rows := sqlmock.NewRows(columns)
	for id := 23; id >= 3; id-- {
		rows.AddRow(id, "daily_checkin", 1, "CHECKIN", 5, 5, 0, 0, now, now)
	}
	mock.ExpectQuery(regexp.QuoteMeta(hgqueries.HGMembershipExperiencePageSQL+hgqueries.HGMembershipExperienceLimitSQL)).
		WithArgs("HG_TEST_USER", 21).WillReturnRows(rows)
	items, next, err := repo.HGExperiencePage(ctx, "HG_TEST_USER", 0)
	if err != nil || len(items) != 20 || items[0].ID != 23 || items[19].ID != 4 || next != 4 {
		t.Fatalf("首屏探测行和游标错误：长度=%d 游标=%d err=%v", len(items), next, err)
	}
	mock.ExpectQuery(regexp.QuoteMeta(hgqueries.HGMembershipExperiencePageSQL+hgqueries.HGMembershipExperienceBeforeSQL+hgqueries.HGMembershipExperienceLimitSQL)).
		WithArgs("HG_TEST_USER", int64(4), 21).WillReturnRows(sqlmock.NewRows(columns).AddRow(3, "order_completed", 1, "ORDER", -5, 0, 1, 0, now, now))
	items, next, err = repo.HGExperiencePage(ctx, "HG_TEST_USER", next)
	if err != nil || len(items) != 1 || items[0].ID != 3 || items[0].Delta != -5 || next != 0 {
		t.Fatalf("末页或负数流水错误：%+v 游标=%d err=%v", items, next, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
