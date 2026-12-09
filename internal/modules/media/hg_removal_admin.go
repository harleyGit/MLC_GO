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
	"time"
)

var hgRemovalUnavailable = errors.New("未启用受信原件清理存储")

type hgLegacyRemovalResult struct {
	Source    string `json:"source"`                  // 旧资源来源，同一来源才可匹配 ID。
	ID        string `json:"id"`                      // 当前目标的来源内 ID，不含路径或对象键。
	Status    string `json:"status"`                  // deleting 为已预约，restored 为已撤销；不代表同步物理删除。
	UndoUntil int64  `json:"undo_until_ms,omitempty"` // Unix 毫秒截止；过期或撤销后不返回。
}

// hgScheduleRemoval 在调用方已锁定权威资源后存储固定 15 分钟窗口，重复提交不推迟时钟。
func hgScheduleRemoval(hgCtx context.Context, hgTx *sql.Tx, hgTarget hgRemovalTarget) (int64, bool, error) {
	var hgDeadline sql.NullInt64 // 记录存在但窗口已过时为 NULL。
	hgErr := hgTx.QueryRowContext(hgCtx, SQL.HGMediaRemovalStateSQL+SQL.HGMediaRemovalLockTailSQL, hgTarget.source, hgTarget.id).Scan(&hgDeadline)
	if !errors.Is(hgErr, sql.ErrNoRows) {
		return hgDeadline.Int64, false, hgErr
	}
	if _, hgErr = hgTx.ExecContext(hgCtx, SQL.HGMediaRemovalScheduleSQL, hgTarget.source, hgTarget.id, hgTarget.actor, hgTarget.scope, hgTarget.key, hgTarget.second); hgErr != nil {
		return 0, false, hgErr
	}
	hgErr = hgTx.QueryRowContext(hgCtx, SQL.HGMediaRemovalStateSQL, hgTarget.source, hgTarget.id).Scan(&hgDeadline)
	return hgDeadline.Int64, true, hgErr
}

// hgLegacyRemoval 按来源锁定本人资产并预约，或按相同来源、归属和截止版本撤销。请求不访问真实存储。
func (s *HGService) hgLegacyRemoval(hgCtx context.Context, hgActor, hgSource, hgID string, hgDeadline int64, hgUndo bool) (hgLegacyRemovalResult, error) {
	hgResult := hgLegacyRemovalResult{Source: hgSource, ID: hgID, Status: "deleting"}
	if hgActor == "" || len(hgActor) > 64 || hgUndo && hgDeadline <= 0 || !hgUndo && hgDeadline != 0 {
		return hgResult, HGErrInvalid
	}
	hgTarget := hgRemovalTarget{source: hgSource, id: hgID, actor: hgActor} // 位置由后续权威行与配置决定。
	var hgLockTarget func(*sql.Tx) error
	if hgSource == hgRemovalIM {
		hgBinaryID, hgErr := hgLegacyIMID(hgID)
		if hgErr != nil {
			return hgResult, hgErr
		}
		hgTarget.scope = s.hgIMRemovalScope
		hgLockTarget = func(hgTx *sql.Tx) error {
			var hgErr error
			hgTarget.key, hgTarget.second, hgErr = hgLockLegacyIM(hgCtx, hgTx, hgActor, hgBinaryID)
			return hgErr
		}
	} else {
		hgSpec, hgNumericID, hgErr := hgLegacyImageID(hgSource, hgID)
		if hgErr != nil {
			return hgResult, hgErr
		}
		if s.hgLegacyImages != nil {
			hgTarget.scope = s.hgLegacyImages.scope
		}
		hgLockTarget = func(hgTx *sql.Tx) error {
			var hgErr error
			hgTarget.key, hgErr = s.hgLockLegacyImage(hgCtx, hgTx, hgSpec, hgNumericID, hgActor)
			return hgErr
		}
	}
	if !hgUndo && hgTarget.scope == "" {
		return hgResult, hgRemovalUnavailable
	}
	hgTx, hgErr := s.db.BeginTx(hgCtx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if hgErr != nil {
		return hgResult, hgErr
	}
	defer hgTx.Rollback()
	if hgUndo {
		// 申请中保存的操作者即原上传者；撤销只操作任务，不改变资产/原业务状态。
		hgResult.Status = "restored"
		if hgErr = hgAdminUndoExec(hgCtx, hgTx, 1, SQL.HGMediaRemovalCancelLegacySQL, hgSource, hgID, hgDeadline, hgActor); hgErr != nil {
			return hgResult, hgErr
		}
		if hgErr = hgAuditLegacyCleanup(hgCtx, hgTx, hgActor, hgSource, hgID, "media.legacy.delete.undo"); hgErr != nil {
			return hgResult, hgErr
		}
	} else {
		if hgErr = hgLockTarget(hgTx); hgErr != nil {
			return hgResult, hgErr
		}
		var hgCreated bool // 重复提交不写重复审计或延长原窗口。
		hgResult.UndoUntil, hgCreated, hgErr = hgScheduleRemoval(hgCtx, hgTx, hgTarget)
		if hgErr != nil {
			return hgResult, hgErr
		}
		if hgCreated {
			hgAction := "media.legacy_image.delete_requested"
			if hgSource == hgRemovalIM {
				hgAction = "media.legacy_im.delete_requested"
			}
			if hgErr = hgAuditLegacyCleanup(hgCtx, hgTx, hgActor, hgSource, hgID, hgAction); hgErr != nil {
				return hgResult, hgErr
			}
		}
	}
	return hgResult, hgTx.Commit()
}

// hgLegacyRemovalHandler 由两组 RouteSpec 分别授予商城与 IM 权限，禁止通过请求切换授权范围。
func (h *HGHandler) hgLegacyRemovalHandler(hgIM, hgUndo bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		hgActor, hgOK := h.hgUser(w, r)
		if !hgOK {
			return
		}
		var hgReq struct {
			Source       string `json:"source"`        // 仅旧商城入口接受来源，IM 入口由路由固定。
			ID           string `json:"id"`            // 源表主键字符串，不是原文件路径。
			UndoUntil    int64  `json:"undo_until_ms"` // 仅撤销请求需要的截止 Unix 毫秒。
			ScheduleOnly bool   `json:"schedule_only"` // 新端请求标记，滚动部署时旧同步清理不识别它且失败关闭。
		}
		hgDecoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		hgDecoder.DisallowUnknownFields()
		if hgDecoder.Decode(&hgReq) != nil || hgDecoder.Decode(new(any)) != io.EOF ||
			hgIM && hgReq.Source != "" || !hgIM && hgReq.Source == hgRemovalIM {
			hgFail(w, r, HGErrInvalid)
			return
		}
		if hgIM {
			hgReq.Source = hgRemovalIM
		}
		hgCtx, hgCancel := context.WithTimeout(r.Context(), 4*time.Second)
		defer hgCancel()
		hgResult, hgErr := h.service.hgLegacyRemoval(hgCtx, hgActor, hgReq.Source, hgReq.ID, hgReq.UndoUntil, hgUndo)
		switch {
		case hgErr == nil:
			HGResponse.SuccessResult(w, r, hgResult)
		case errors.Is(hgErr, hgRemovalUnavailable):
			HGResponse.HGFailStatus(w, r, http.StatusServiceUnavailable, HGResponse.ServiceUnavailable)
		case errors.Is(hgErr, hgLegacyImageOrigin):
			HGResponse.HGFailStatus(w, r, http.StatusConflict, HGResponse.HGErrorResult{
				Code: HGResponse.InvalidParam.Code, Message: "无法确认旧图片的原始存储位置，未安排删除。",
			})
		case hgUndo && errors.Is(hgErr, HGErrConflict):
			hgAdminUndoConflict(w, r)
		default:
			hgAdminActionFail(w, r, hgErr)
		}
	}
}
