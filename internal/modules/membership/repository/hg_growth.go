package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"MLC_GO/internal/modules/membership/model"
	"MLC_GO/internal/outbox"
	hgqueries "MLC_GO/internal/pkg/mysql/queries"
)

const HGExperiencePageSize = 20 // 本人公开流水的默认页大小，不含探测下一页的行。

type hgGrowthReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// HGRepository 使用与用户身份、成长流水和 Outbox 相同的权威 MySQL。
type HGRepository struct {
	db     *sql.DB            // 应用持有的连接池，仓储不负责关闭。
	outbox *outbox.Repository // 与成长事务同库的领域事件发件箱。
	clock  hgClock            // 事务内可信时钟，默认读取数据库 UTC 毫秒。
}

// HGNewRepository 装配成长仓储和同库 Outbox，topic 为空时沿用领域事件默认主题。
func HGNewRepository(db *sql.DB, topic string) *HGRepository {
	return &HGRepository{db: db, outbox: outbox.NewRepository(db, topic), clock: hgDatabaseClock}
}

// HGLevels 返回当前完整等级配置，缺行及错误排序作为配置失效处理。
func (r *HGRepository) HGLevels(ctx context.Context) ([]model.HGLevel, error) {
	return hgLevels(ctx, r.db)
}

func hgLevels(ctx context.Context, db hgGrowthReader) ([]model.HGLevel, error) {
	rows, err := db.QueryContext(ctx, hgqueries.HGMembershipLevelsSQL)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	levels := make([]model.HGLevel, 0, 7)
	for rows.Next() {
		var level model.HGLevel
		if err := rows.Scan(&level.Version, &level.Level, &level.Name, &level.MinimumEXP); err != nil {
			return nil, err
		}
		if int(level.Level) != len(levels) || level.Name == "" ||
			(level.Level == 0 && level.MinimumEXP != 0) ||
			(level.Level > 0 && level.MinimumEXP <= levels[len(levels)-1].MinimumEXP) {
			return nil, errors.New("会员等级配置缺失或顺序错误")
		}
		levels = append(levels, level)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(levels) != 7 {
		return nil, errors.New("会员等级配置必须覆盖 LV0 至 LV6")
	}
	return levels, nil
}

// HGProfile 点查存在的用户。从未获得奖励的旧用户也有可读的初始档案。
func (r *HGRepository) HGProfile(ctx context.Context, userID string) (model.HGProfile, error) {
	var profile model.HGProfile
	err := r.db.QueryRowContext(ctx, hgqueries.HGMembershipProfileSQL, userID).Scan(
		&profile.UserID, &profile.Experience, &profile.Level, &profile.LevelConfigVersion, &profile.Version)
	return profile, err
}

// HGRule 读取业务发生时刻适用的规则版本，保留显式停用结果。
func (r *HGRepository) HGRule(ctx context.Context, code string, occurredAt time.Time) (model.HGRule, error) {
	return hgRule(ctx, r.db, code, occurredAt)
}

func hgRule(ctx context.Context, db hgGrowthReader, code string, occurredAt time.Time) (model.HGRule, error) {
	var rule model.HGRule
	err := db.QueryRowContext(ctx, hgqueries.HGMembershipRuleSQL, code, occurredAt.UTC()).Scan(
		&rule.Code, &rule.Version, &rule.Name, &rule.RewardEXP, &rule.SpendStepCent, &rule.Period,
		&rule.MaxDailyCount, &rule.MaxDailyEXP, &rule.Enabled)
	return rule, err
}

// HGExperiencePage 查询用户倒序流水。返回的 next 为 0 时已到最后一页。
func (r *HGRepository) HGExperiencePage(ctx context.Context, userID string, before uint64) ([]model.HGExperienceEntry, uint64, error) {
	query := hgqueries.HGMembershipExperiencePageSQL
	args := []any{userID}
	if before != 0 {
		query += hgqueries.HGMembershipExperienceBeforeSQL
		args = append(args, before)
	}
	args = append(args, HGExperiencePageSize+1)
	rows, err := r.db.QueryContext(ctx, query+hgqueries.HGMembershipExperienceLimitSQL, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items := make([]model.HGExperienceEntry, 0, HGExperiencePageSize+1)
	for rows.Next() {
		var item model.HGExperienceEntry
		if err := rows.Scan(&item.ID, &item.RuleCode, &item.RuleVersion, &item.SourceType,
			&item.Delta, &item.BalanceAfter, &item.LevelBefore, &item.LevelAfter, &item.OccurredAt, &item.CreatedAt); err != nil {
			return nil, 0, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if len(items) > HGExperiencePageSize {
		items = items[:HGExperiencePageSize]
		return items, items[len(items)-1].ID, nil
	}
	return items, 0, nil
}
