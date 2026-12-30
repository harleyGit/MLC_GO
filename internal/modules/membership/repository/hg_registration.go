package repository

import (
	"context"
	"database/sql"
	"errors"

	q "MLC_GO/internal/pkg/mysql/queries"
)

// HGInitializeRegistrationProfile 为刚插入的用户建立 LV0、零 EXP 的成长快照。
// 调用方持有用户写入事务，且仅在用户和快照均写入后提交。
func HGInitializeRegistrationProfile(ctx context.Context, tx *sql.Tx, userID string) error {
	hgResult, err := tx.ExecContext(ctx, q.HGMembershipProfileInitSQL, userID)
	if err != nil {
		return err
	}
	hgAffected, err := hgResult.RowsAffected()
	if err != nil {
		return err
	}
	// 缺少生效等级配置时 INSERT SELECT 不报 SQL 错误，也不会写入任何快照。
	if hgAffected != 1 {
		return errors.New("新用户会员快照未写入")
	}
	return nil
}
