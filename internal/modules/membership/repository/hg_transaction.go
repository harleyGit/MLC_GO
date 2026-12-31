package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"MLC_GO/internal/modules/membership/model"
	q "MLC_GO/internal/pkg/mysql/queries"
)

// hgClock 从当前事务取得可信时间。测试可注入固定时刻，线上使用数据库 UTC 时钟。
type hgClock func(context.Context, *sql.Tx) (time.Time, error)

func hgDatabaseClock(ctx context.Context, tx *sql.Tx) (time.Time, error) {
	var now time.Time
	err := tx.QueryRowContext(ctx, q.HGMembershipNowSQL).Scan(&now)
	return model.HGPersistedTime(now), err
}

// hgWithUserTx 在单库布局下按用户串行化本地写入。身份锁先于 profile、授权、计数和流水。
// 回调只执行同库操作，使用规范身份。提交结果未知时由业务幂等键处理重投。
func (r *HGRepository) hgWithUserTx(ctx context.Context, userID string, operation func(*sql.Tx, string) error) error {
	tx, err := r.HGRouteUser(userID).DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var canonical string
	if err := tx.QueryRowContext(ctx, q.HGMembershipUserLockSQL, userID).Scan(&canonical); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errors.Join(HGErrUserNotFound, err)
		}
		return err
	}
	if err := operation(tx, canonical); err != nil {
		return err
	}
	return tx.Commit()
}
