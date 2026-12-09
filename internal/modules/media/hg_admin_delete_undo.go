package media

import (
	SQL "MLC_GO/internal/pkg/mysql/queries"
	HGResponse "MLC_GO/internal/response"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

// hgUndoAdminDelete 按会话、资源、任务顺序撤销预约，不访问对象存储；兼容部署前已入队的管理任务。
func (s *HGService) hgUndoAdminDelete(ctx context.Context, actor, asset string, deadline int64) (hgAdminDeleteResult, error) {
	var result hgAdminDeleteResult
	if !hgCanonicalAssetID(asset) || actor == "" || len(actor) > 64 || deadline <= 0 {
		return result, HGErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	var upload, sessionOwner, sessionPurpose, sessionMIME, sessionKey, sessionStatus string
	var protected bool
	err = tx.QueryRowContext(ctx, SQL.HGMediaAdminDeleteSessionSQL, asset).
		Scan(&upload, &sessionOwner, &sessionPurpose, &sessionMIME, &sessionKey, &sessionStatus, &protected)
	if errors.Is(err, sql.ErrNoRows) {
		return result, HGErrNotFound
	}
	if err != nil {
		return result, err
	}
	var owner, purpose, mime, key, bucket, state string
	var sealed sql.NullString
	err = tx.QueryRowContext(ctx, SQL.HGMediaAdminDeleteAssetSQL, asset).Scan(&owner, &purpose, &mime, &key, &bucket, &state, &sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return result, HGErrNotFound
	}
	if err != nil {
		return result, err
	}
	suffix := strings.ReplaceAll(asset, "-", "")
	if owner == "" || owner != sessionOwner || purpose != sessionPurpose || mime != sessionMIME || key != sessionKey ||
		bucket != s.bucket || key != "quarantine/"+suffix || sealed.Valid && sealed.String != "sealed/"+suffix ||
		!hgAdminCanDeletePurpose(actor, owner, purpose, mime) {
		return result, HGErrNotFound
	}
	if hgAdminRemovalStateValid(state, sessionStatus) {
		if err = hgAdminUndoExec(ctx, tx, 1, SQL.HGMediaRemovalCancelNewSQL, hgRemovalNew, asset, deadline); err != nil {
			return result, err
		}
		if err = hgAuditAdminDelete(ctx, tx, actor, asset, "media.asset.delete.undo", `{"status":"`+state+`"}`); err != nil {
			return result, err
		}
		return hgAdminDeleteResult{AssetID: asset, Status: state}, tx.Commit()
	}
	if state != "deleting" || sessionStatus != state {
		return result, HGErrConflict
	}
	var previous sql.NullString
	if err = tx.QueryRowContext(ctx, SQL.HGMediaAdminUndoStateSQL, asset).Scan(&previous); err != nil {
		return result, err
	}
	if previous.String != "ready" && previous.String != "failed" {
		return result, HGErrConflict
	}
	jobIDs, err := hgLockAdminUndoJobs(ctx, tx, asset, bucket, key, "sealed/"+suffix)
	if err != nil {
		return result, err
	}
	if err = hgAdminUndoExec(ctx, tx, 2, SQL.HGMediaAdminUndoDeleteJobsSQL, jobIDs[0], jobIDs[1], asset, deadline); err != nil {
		return result, err
	}
	if err = hgAdminUndoExec(ctx, tx, 1, SQL.HGMediaAdminUndoAssetSQL, previous.String, asset); err != nil {
		return result, err
	}
	if err = hgAdminUndoExec(ctx, tx, 1, SQL.HGMediaAdminUndoSessionSQL, previous.String, asset); err != nil {
		return result, err
	}
	if err = hgAuditAdminDelete(ctx, tx, actor, asset, "media.asset.delete.undo", `{"status":"`+previous.String+`"}`); err != nil {
		return result, err
	}
	if err = tx.Commit(); err != nil {
		return result, err
	}
	return hgAdminDeleteResult{AssetID: asset, Status: previous.String}, nil
}

func hgLockAdminUndoJobs(ctx context.Context, tx *sql.Tx, asset, bucket, key, sealed string) ([2]uint64, error) {
	var ids [2]uint64
	rows, err := tx.QueryContext(ctx, SQL.HGMediaAdminUndoLockJobsSQL, bucket, key, sealed, asset)
	if err != nil {
		return ids, err
	}
	defer rows.Close()
	i := 0
	for rows.Next() {
		if i >= len(ids) {
			return ids, HGErrConflict
		}
		if err = rows.Scan(&ids[i]); err != nil {
			return ids, err
		}
		i++
	}
	if err = rows.Err(); err != nil {
		return ids, err
	}
	if i != len(ids) {
		return ids, HGErrConflict
	}
	return ids, nil
}

func hgAdminUndoExec(ctx context.Context, tx *sql.Tx, expected int64, query string, args ...any) error {
	res, err := tx.ExecContext(ctx, query, args...)
	return hgRequireRows(res, err, expected)
}

// hgRequireRows 确认主键/CAS 写入的影响范围；零行不能当作阶段提交成功。
func hgRequireRows(res sql.Result, err error, expected int64) error {
	if err != nil {
		return err
	}
	count, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if count != expected {
		return HGErrConflict
	}
	return nil
}

func (h *HGHandler) hgAdminUndoDelete(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.hgUser(w, r)
	if !ok {
		return
	}
	var req struct {
		AssetID   string `json:"asset_id"`      // 新媒体 UUID。
		UndoUntil int64  `json:"undo_until_ms"` // 当前删除申请的截止 Unix 毫秒，必须与后端保存的任务一致。
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&req) != nil || decoder.Decode(new(any)) != io.EOF {
		hgFail(w, r, HGErrInvalid)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	result, err := h.service.hgUndoAdminDelete(ctx, actor, req.AssetID, req.UndoUntil)
	if errors.Is(err, HGErrConflict) || errors.Is(err, HGErrNotFound) {
		hgAdminUndoConflict(w, r)
		return
	}
	if err != nil {
		hgFail(w, r, err)
		return
	}
	HGResponse.SuccessResult(w, r, result)
}

func hgAdminUndoConflict(w http.ResponseWriter, r *http.Request) {
	HGResponse.HGFailStatus(w, r, http.StatusConflict, HGResponse.HGErrorResult{Code: HGResponse.InvalidParam.Code, Message: "无法撤销：撤销期限已过、清理已开始或申请不可撤销"})
}
