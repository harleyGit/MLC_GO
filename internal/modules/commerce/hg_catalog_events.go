package commerce

import (
	"MLC_GO/internal/events"
	commerceevents "MLC_GO/internal/events/commerce"
	"MLC_GO/internal/outbox"
	q "MLC_GO/internal/pkg/mysql/queries"
	"context"
	"database/sql"
	"errors"
)

// HGWithCatalogOutbox 在生产模块装配阶段启用商品事件。不启用时 MySQL 同步投影仍然有效。
func (r *HGRepository) HGWithCatalogOutbox(topic string) *HGRepository {
	if topic != "" {
		r.catalogOutbox = outbox.NewRepository(r.db, topic)
	}
	return r
}

func (r *HGRepository) hgPublishCatalogEvent(ctx context.Context, tx *sql.Tx, id string, version uint64) error {
	if r.catalogOutbox == nil {
		return nil
	}
	return r.catalogOutbox.SaveTx(ctx, tx, commerceevents.HGCatalogEvent{EventMeta: events.NewEventMeta(ctx), ProductID: id, ProductVersion: version})
}

// HGProjectCatalogEvent 以商品水位幂等重放，事件载荷绝不覆盖 MySQL 中的价格、店铺、状态或库存。
func (r *HGRepository) HGProjectCatalogEvent(ctx context.Context, id, eventID string, version uint64) error {
	if !hgID(id) || !hgID(eventID) || version == 0 {
		return ErrHGInvalid
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var current, published uint64
	err = tx.QueryRowContext(ctx, q.HGCommerceProjectionLockSQL, id).Scan(&current, &published)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // 权威商品不存在，不能从消息重新创建。
	}
	if err != nil {
		return err
	}
	if version > current {
		return ErrHGConflict
	}
	var previous uint64
	var lastEvent string
	err = tx.QueryRowContext(ctx, q.HGCommerceInboxReadSQL, id).Scan(&previous, &lastEvent)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if previous >= version {
		return nil
	}
	if published != 0 && version == current {
		if _, err = tx.ExecContext(ctx, q.HGCommerceProjectionRefreshSQL, id); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, q.HGCommerceInboxWriteSQL, id, version, eventID); err != nil {
		return err
	}
	return tx.Commit()
}

func hgFrozenSale(status string) bool { return status == "DELETED" || status == "BANNED" }

// HGBanProduct 将商品从交易和公开目录撤回，不删除快照和原订单，拒绝商家以平台权限自封禁。
func (s *HGService) HGBanProduct(ctx context.Context, actor, id, reason string) error {
	if err := s.hgReviewAllowed(ctx, actor); err != nil {
		return err
	}
	if !hgID(id) || !hgText(reason, 256, true) {
		return ErrHGInvalid
	}
	tx, err := s.repo.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var p HGProduct
	var owner, category string
	err = tx.QueryRowContext(ctx, q.HGCommerceReviewLockSQL, id).Scan(&p.AuditStatus, &p.SaleStatus, &p.Version, &p.DraftVersion, &p.PublishedVersion, &owner, &category)
	if err != nil {
		return hgPublicMissing(err)
	}
	if owner == actor {
		return ErrHGForbidden
	}
	if hgFrozenSale(p.SaleStatus) {
		return ErrHGConflict
	}
	if _, err = tx.ExecContext(ctx, q.HGCommerceBanAuditSQL, id, actor, reason); err != nil {
		return hgDBError(err)
	}
	if err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceProductStateSQL, p.AuditStatus, "BANNED", p.DraftVersion, p.PublishedVersion, id, p.Version)); err != nil {
		return err
	}
	if err = s.repo.hgPublishCatalogEvent(ctx, tx, id, p.Version+1); err != nil {
		return err
	}
	return tx.Commit()
}
