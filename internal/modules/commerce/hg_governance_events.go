package commerce

import (
	"MLC_GO/internal/events"
	commerceevents "MLC_GO/internal/events/commerce"
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
)

func (r *HGRepository) hgCommerceAdminAudit(ctx context.Context, tx *sql.Tx, actor, action, id string, detail any) error {
	kind := commerceevents.HGGovernanceTarget(action)
	if kind == "" || actor == "" {
		return ErrHGInvalid
	}
	raw, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	meta := events.NewEventMeta(ctx)
	if !hgID(meta.TraceID) {
		meta.TraceID = util.GetTID(ctx)
	}
	if !hgID(meta.TraceID) {
		meta.TraceID = ""
	}
	if !hgID(meta.RequestID) {
		meta.RequestID = meta.TraceID
	}
	result, err := tx.ExecContext(ctx, q.HGInsertIAMAudit, actor, action, kind, id, meta.RequestID, raw)
	if err != nil {
		return fmt.Errorf("写入商城治理审计失败: %w", err)
	}
	if r.catalogOutbox == nil {
		return nil
	}
	audit, err := result.LastInsertId()
	if err != nil || audit <= 0 {
		return errors.New("未获取商城治理审计序号")
	}
	return r.catalogOutbox.SaveTx(ctx, tx, commerceevents.HGGovernanceEvent{EventMeta: meta, Action: action, EntityID: id, AuditID: uint64(audit)})
}

// hgGovernanceInboxKey 复用已有 Inbox，不与仅允许安全 ASCII ID 的商品键冲突。
func hgGovernanceInboxKey(kind, id string) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + id))
	return "g:" + hex.EncodeToString(sum[:31])
}

// HGProjectGovernanceEvent 只接受存在的审计事实；重复、乱序不会回退水位，也不会覆盖 MySQL 或触发全目录重建。
func (r *HGRepository) HGProjectGovernanceEvent(ctx context.Context, event commerceevents.HGGovernanceEvent, eventID string) error {
	kind := commerceevents.HGGovernanceTarget(event.Action)
	if kind == "" || !hgID(event.EntityID) || !hgID(eventID) || event.AuditID == 0 {
		return ErrHGInvalid
	}
	res, err := r.db.ExecContext(ctx, q.HGCommerceGovernanceInboxWriteSQL,
		hgGovernanceInboxKey(kind, event.EntityID), eventID, event.AuditID, event.Action, kind, event.EntityID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 0 {
		return err
	}
	// 0 可能是重复/乱序，也可能不存在对应审计。只读主键确认后才允许提交消费位点。
	var matched bool
	if err = r.db.QueryRowContext(ctx, q.HGCommerceGovernanceAuditExistsSQL, event.AuditID, event.Action, kind, event.EntityID).Scan(&matched); err != nil {
		return err
	}
	if !matched {
		return commerceevents.ErrHGMissingGovernanceAudit
	}
	return nil
}
