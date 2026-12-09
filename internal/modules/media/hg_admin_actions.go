package media

import (
	SQL "MLC_GO/internal/pkg/mysql/queries"
	Utils "MLC_GO/internal/pkg/utils"
	HGResponse "MLC_GO/internal/response"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
)

// hgAdminReadResult 是管理端单资源读授权，预览和下载的公开 URL 字段由各自入口决定。
type hgAdminReadResult struct {
	URL       string // 封存对象短期 GET URL，不可缓存或落日志。
	MIME      string // 审核与申请均匹配的 MIME。
	ExpiresIn int    // 签名有效期（秒）；图片/附件 30，音视频 300。
}

type hgAdminDeleteResult struct {
	AssetID   string `json:"asset_id"`                // 本次提交的新媒体 UUID。
	Status    string `json:"status"`                  // deleting 表示已入队，deleted 表示此前已清理；不是同步删除。
	UndoUntil int64  `json:"undo_until_ms,omitempty"` // 可撤销管理申请的 Unix 毫秒截止时间；不可撤销时省略。
}

const (
	hgAdminAssetDeleteAction = "media.asset.delete"
	hgAdminAssetDeleteTarget = "media_asset"
)

func hgCanonicalAssetID(asset string) bool {
	id, err := uuid.Parse(asset)
	return err == nil && id != uuid.Nil && id.String() == asset
}

// 音视频草稿只允许原上传者处理；不把管理员角色作视频稿件、IM 会话或其他私有数据的业务授权。
func hgAdminAVDraftPurpose(purpose string) bool {
	switch purpose {
	case "video_source", "comment_video", "chat_audio", "chat_video":
		return true
	default:
		return false
	}
}

// hgAdminFileExtension 只允许聊天文件及客服 PDF 草稿，不把实名认证等用途归为普通文件。
func hgAdminFileExtension(purpose, contentType string) string {
	if (purpose == "chat_file" && (contentType == "application/pdf" || contentType == "application/zip")) ||
		(purpose == "support_evidence" && contentType == "application/pdf") {
		return hgPolicies[purpose].mimes[contentType]
	}
	return ""
}

func hgAdminCanDeletePurpose(actor, owner, purpose, contentType string) bool {
	return hgOwnerReadPurpose(purpose) || actor == owner &&
		(hgAdminAVDraftPurpose(purpose) || hgAdminFileExtension(purpose, contentType) != "")
}

// hgAdminPurgeRequested 从与任务原子提交的审计识别管理端硬删除请求，自动清理不带此意图。
func hgAdminPurgeRequested(ctx context.Context, tx *sql.Tx, asset string) (bool, error) {
	var requested bool
	err := tx.QueryRowContext(ctx, SQL.HGMediaAdminPurgeRequestedSQL, asset).Scan(&requested)
	return requested, err
}

// hgReadAdminAsset 复用封存对象和会话校验，下载模式不接受既有的预览用途。
func (s *HGService) hgReadAdminAsset(ctx context.Context, actor, asset string, attachment bool) (hgAdminReadResult, error) {
	var result hgAdminReadResult
	if !hgCanonicalAssetID(asset) || actor == "" {
		return result, HGErrInvalid
	}
	if s.previewRead == nil {
		return result, errors.New("媒体读取未配置")
	}
	var owner, purpose, contentType, status, bucket, session string
	var key sql.NullString
	var referenced bool
	err := s.db.QueryRowContext(ctx, SQL.HGMediaAdminPreviewSQL, asset).
		Scan(&owner, &purpose, &contentType, &status, &bucket, &key, &session, &referenced)
	if errors.Is(err, sql.ErrNoRows) {
		return result, HGErrNotFound
	}
	if err != nil {
		return result, err
	}
	sealedKey := "sealed/" + strings.ReplaceAll(asset, "-", "")
	if owner == "" || bucket != s.bucket || status != "ready" || !key.Valid || key.String != sealedKey ||
		(session != "ready" && session != "attached") || hgPolicies[purpose].mimes[contentType] == "" {
		return result, HGErrNotFound
	}
	ttl := 30 * time.Second // 图片和附件只需在短窗口内发起一次 GET。
	var disposition string  // 空值保留预览行为，附件通过 S3 响应头强制下载。
	ownedDraft := actor == owner && session == "ready" && !referenced
	switch {
	case attachment:
		ext := hgAdminFileExtension(purpose, contentType)
		if !ownedDraft || ext == "" {
			return result, HGErrNotFound
		}
		disposition = mime.FormatMediaType("attachment", map[string]string{"filename": "asset-" + asset + "." + ext})
	case strings.HasPrefix(contentType, "image/") && hgOwnerReadPurpose(purpose):
	case (strings.HasPrefix(contentType, "video/") || strings.HasPrefix(contentType, "audio/")) &&
		hgAdminAVDraftPurpose(purpose) && ownedDraft:
		ttl = 5 * time.Minute
	default:
		return result, HGErrNotFound
	}
	link, err := s.previewRead.hgSignRead(ctx, sealedKey, ttl, disposition)
	if err != nil {
		return result, err
	}
	return hgAdminReadResult{URL: link, MIME: contentType, ExpiresIn: int(ttl / time.Second)}, nil
}

// hgDeleteAdminAsset 锁定会话和资源，核验原有权限与存储后预约；不改读取状态或拒绝已有业务引用。
func (s *HGService) hgDeleteAdminAsset(ctx context.Context, actor, asset string) (hgAdminDeleteResult, error) {
	var result hgAdminDeleteResult
	if !hgCanonicalAssetID(asset) || actor == "" || len(actor) > 64 {
		return result, HGErrInvalid
	}
	if s.sealed == nil {
		return result, errors.New("媒体后台清理未配置")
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
	var owner, purpose, contentType, key, bucket, status string
	var sealed sql.NullString
	suffix := strings.ReplaceAll(asset, "-", "")
	err = tx.QueryRowContext(ctx, SQL.HGMediaAdminDeleteAssetSQL, asset).
		Scan(&owner, &purpose, &contentType, &key, &bucket, &status, &sealed)
	if errors.Is(err, sql.ErrNoRows) {
		// 主记录移除后，用已终结的会话保留授权和重复提交语义；未见管理删除申请时仍按不存在处理。
		if sessionStatus == "deleted" && sessionOwner != "" && sessionKey == "quarantine/"+suffix &&
			hgAdminCanDeletePurpose(actor, sessionOwner, sessionPurpose, sessionMIME) {
			requested, err := hgAdminPurgeRequested(ctx, tx, asset)
			if err != nil {
				return result, err
			}
			if requested {
				if s.hgNewRemovalScope != "" {
					var hgDeadline sql.NullInt64
					hgErr := tx.QueryRowContext(ctx, SQL.HGMediaRemovalStateSQL, hgRemovalNew, asset).Scan(&hgDeadline)
					if hgErr == nil {
						// 登记已删不等于原件已回收；仍有持久任务时不能响应 deleted。
						return hgAdminDeleteResult{AssetID: asset, Status: "deleting"}, nil
					}
					if !errors.Is(hgErr, sql.ErrNoRows) {
						return result, hgErr
					}
				}
				return hgAdminDeleteResult{AssetID: asset, Status: "deleted"}, nil
			}
		}
		return result, HGErrNotFound
	}
	if err != nil {
		return result, err
	}
	sealedKey := "sealed/" + suffix
	ownedFile := owner == actor && hgAdminFileExtension(purpose, contentType) != ""
	if owner == "" || owner != sessionOwner || purpose != sessionPurpose || contentType != sessionMIME || key != sessionKey ||
		bucket != s.bucket || key != "quarantine/"+suffix || sealed.Valid && sealed.String != sealedKey ||
		!hgAdminCanDeletePurpose(actor, owner, purpose, contentType) {
		return result, HGErrNotFound
	}
	if status == sessionStatus && status == "deleting" {
		return hgAdminPendingDelete(ctx, tx, asset)
	}
	if status == sessionStatus && status == "deleted" {
		return s.hgPurgePreviouslyDeleted(ctx, tx, actor, asset)
	}
	if protected || !hgAdminRemovalStateValid(status, sessionStatus) || status == "failed" && ownedFile ||
		(ownedFile && !sealed.Valid) {
		return result, HGErrConflict
	}
	if s.hgNewRemovalScope == "" {
		return result, hgRemovalUnavailable
	}
	hgDeadline, hgCreated, err := hgScheduleRemoval(ctx, tx, hgRemovalTarget{
		source: hgRemovalNew, id: asset, actor: actor, scope: s.hgNewRemovalScope, key: key, second: sealedKey,
	})
	if err != nil {
		return result, err
	}
	if hgCreated {
		if err = hgAuditAdminDelete(ctx, tx, actor, asset, hgAdminAssetDeleteAction, `{"status":"scheduled","purge_asset":true}`); err != nil {
			return result, err
		}
	}
	if err = tx.Commit(); err != nil {
		return result, err
	}
	return hgAdminDeleteResult{AssetID: asset, Status: "deleting", UndoUntil: hgDeadline}, nil
}

// hgAdminRemovalStateValid 保留上传/审核保护；业务绑定的已审核会话不再被误当成状态冲突。
func hgAdminRemovalStateValid(hgAsset, hgSession string) bool {
	return hgAsset == "ready" && (hgSession == "ready" || hgSession == "attached") ||
		hgAsset == "failed" && hgSession == "failed"
}

func hgAdminPendingDelete(ctx context.Context, tx *sql.Tx, asset string) (hgAdminDeleteResult, error) {
	var deadline sql.NullInt64
	// 这段SQL的用意是：根据资源 ID（asset_id），判断该媒体资源是否还可以撤销删除。如果可以，返回撤销删除的截止时间（毫秒级时间戳）；否则返回 NULL
	err := tx.QueryRowContext(ctx, SQL.HGMediaAdminUndoDeadlineSQL, asset).Scan(&deadline)
	return hgAdminDeleteResult{AssetID: asset, Status: "deleting", UndoUntil: deadline.Int64}, err
}

// hgPurgePreviouslyDeleted 仅在显式重提历史管理删除时补删主记录，不重新提交 S3 删除。
func (s *HGService) hgPurgePreviouslyDeleted(ctx context.Context, tx *sql.Tx, actor, asset string) (hgAdminDeleteResult, error) {
	var managed bool
	err := tx.QueryRowContext(ctx, SQL.HGMediaAdminDeleteHistorySQL, asset).Scan(&managed)
	if err != nil {
		return hgAdminDeleteResult{}, err
	}
	result := hgAdminDeleteResult{AssetID: asset, Status: "deleted"}
	if !managed {
		return result, nil
	}
	if err = s.hgPurgeAdminAsset(ctx, tx, asset, "deleted"); err != nil {
		return hgAdminDeleteResult{}, err
	}
	if err = hgAuditAdminDelete(ctx, tx, actor, asset, hgAdminAssetDeleteAction, `{"status":"deleted","purge_asset":true}`); err != nil {
		return hgAdminDeleteResult{}, err
	}
	if _, err = tx.ExecContext(ctx, SQL.HGMediaMarkFinalizedSQL, asset); err != nil {
		return hgAdminDeleteResult{}, err
	}
	if err = tx.Commit(); err != nil {
		return hgAdminDeleteResult{}, err
	}
	return result, nil
}

func hgAuditAdminDelete(ctx context.Context, tx *sql.Tx, actor, asset, action, detail string) error {
	trace := Utils.From(ctx)
	if trace == "" || len(trace) > 64 {
		trace = Utils.GenerateTID()
	}
	_, err := tx.ExecContext(ctx, SQL.HGInsertIAMAudit, actor, action, hgAdminAssetDeleteTarget, asset, trace, detail)
	return err
}

func (h *HGHandler) hgAdminPreview(w http.ResponseWriter, r *http.Request) {
	h.hgAdminRead(w, r, false)
}

func (h *HGHandler) hgAdminDownload(w http.ResponseWriter, r *http.Request) {
	h.hgAdminRead(w, r, true)
}

// hgAdminRead 从鉴权主体申请短时签名，预览与下载返回独立的 URL 字段。
func (h *HGHandler) hgAdminRead(w http.ResponseWriter, r *http.Request, attachment bool) {
	actor, ok := h.hgUser(w, r)
	if !ok {
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query) != 1 || len(query["asset_id"]) != 1 {
		hgFail(w, r, HGErrInvalid)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	result, err := h.service.hgReadAdminAsset(ctx, actor, query.Get("asset_id"), attachment)
	if err != nil {
		hgAdminActionFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	urlField := "preview_url"
	if attachment {
		urlField = "download_url"
	}
	HGResponse.SuccessResult(w, r, map[string]any{urlField: result.URL, "mime_type": result.MIME, "expires_in": result.ExpiresIn})
}

func (h *HGHandler) hgAdminDelete(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.hgUser(w, r)
	if !ok {
		return
	}
	var req struct {
		AssetID      string `json:"asset_id"`      // 新媒体 UUID；不接收来源、对象键或他人身份。
		ScheduleOnly bool   `json:"schedule_only"` // 新端传 true 让旧服务拒绝不支持的新协议；此路由始终只预约。
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&req) != nil || decoder.Decode(new(any)) != io.EOF {
		hgFail(w, r, HGErrInvalid)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	result, err := h.service.hgDeleteAdminAsset(ctx, actor, req.AssetID)
	if err != nil {
		hgAdminActionFail(w, r, err)
		return
	}
	HGResponse.SuccessResult(w, r, result)
}

func hgAdminActionFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, hgRemovalUnavailable):
		HGResponse.HGFailStatus(w, r, http.StatusServiceUnavailable, HGResponse.ServiceUnavailable)
	case errors.Is(err, HGErrNotFound):
		HGResponse.HGFailStatus(w, r, http.StatusNotFound, HGResponse.HGErrorResult{Code: HGResponse.InvalidParam.Code, Message: "资源不存在或不允许该操作"})
	case errors.Is(err, HGErrConflict):
		HGResponse.HGFailStatus(w, r, http.StatusConflict, HGResponse.HGErrorResult{Code: HGResponse.InvalidParam.Code, Message: "资源处于保护期、已在清理中或当前状态不允许操作"})
	default:
		hgFail(w, r, err)
	}
}
