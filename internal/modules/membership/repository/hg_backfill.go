package repository

import (
	"context"
	"database/sql"
	"errors"

	q "MLC_GO/internal/pkg/mysql/queries"
)

const hgProfileBackfillJob = "profiles:v1" // 所有运行者共用这一持久任务水位。

// HGProfileBackfillBatch 是一次已提交的有界初始档案回填结果。
type HGProfileBackfillBatch struct {
	LastID   uint64 // 本批推进后的 users 自增主键水位。
	TargetID uint64 // 首次执行固定的 users 自增主键上界。
	Scanned  int    // 本批实际锁定并检查的账号行数，含旧空标识行。
}

// HGBackfillProfiles 执行一批历史账号初始化。运行方限速调用，直至 LastID 等于 TargetID。
func (r *HGRepository) HGBackfillProfiles(ctx context.Context, limit int) (HGProfileBackfillBatch, error) {
	return r.hgBackfillProfiles(ctx, hgProfileBackfillJob, limit)
}

func (r *HGRepository) hgBackfillProfiles(ctx context.Context, job string, limit int) (HGProfileBackfillBatch, error) {
	var batch HGProfileBackfillBatch
	if limit < 1 || limit > 100 {
		return batch, errors.New("每批会员档案回填限 1 至 100 行")
	}
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return batch, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, q.HGMembershipBackfillStartSQL, job); err != nil {
		return batch, err
	}
	if err := tx.QueryRowContext(ctx, q.HGMembershipBackfillCheckpointSQL, job).Scan(&batch.TargetID, &batch.LastID); err != nil {
		return batch, err
	}
	if batch.LastID < batch.TargetID {
		if err := hgBackfillProfilesBatch(ctx, tx, job, limit, &batch); err != nil {
			return HGProfileBackfillBatch{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return HGProfileBackfillBatch{}, err
	}
	return batch, nil
}

func hgBackfillProfilesBatch(ctx context.Context, tx *sql.Tx, job string, limit int, batch *HGProfileBackfillBatch) error {
	rows, err := tx.QueryContext(ctx, q.HGMembershipBackfillUserIDsSQL, batch.LastID, batch.TargetID, limit)
	if err != nil {
		return err
	}
	var last uint64
	for rows.Next() {
		if err := rows.Scan(&last); err != nil {
			rows.Close()
			return err
		}
		batch.Scanned++
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if batch.Scanned > 0 {
		var version uint64
		if err := tx.QueryRowContext(ctx, q.HGMembershipBackfillVersionSQL).Scan(&version); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, q.HGMembershipBackfillInsertSQL, batch.LastID, last); err != nil {
			return err
		}
	}
	if batch.Scanned < limit {
		last = batch.TargetID // 主键空洞及已删除的尾部记录也计入完成水位。
	}
	result, err := tx.ExecContext(ctx, q.HGMembershipBackfillAdvanceSQL, last, job, batch.LastID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return errors.New("会员档案回填水位未推进")
	}
	batch.LastID = last
	return nil
}
