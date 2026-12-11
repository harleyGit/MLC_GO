package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	"MLC_GO/internal/response/hgerrors"
	"context"
	"database/sql"
	"errors"
)

// hgReadPublicationReceipt 在当前商品与操作下重放历史成功；键复用到另一版本明确冲突。
func hgReadPublicationReceipt(ctx context.Context, tx *sql.Tx, id, operation, key string, version uint64) (bool, error) {
	if key == "" {
		return false, nil
	}
	var previous uint64
	err := tx.QueryRowContext(ctx, q.HGCommercePublicationReceiptSQL, id, operation, key).Scan(&previous)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err == nil && previous != version {
		return false, hgerrors.Wrap(hgerrors.HGCommonIdempotencyConflict, ErrHGConflict)
	}
	return err == nil, err
}

func hgSavePublicationReceipt(ctx context.Context, tx *sql.Tx, id, operation, key string, version uint64) error {
	if key == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, q.HGCommercePublicationReceiptSaveSQL, id, operation, key, version)
	return err
}
