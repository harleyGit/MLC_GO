package media

import (
	SQL "MLC_GO/internal/pkg/mysql/queries"
	HGResponse "MLC_GO/internal/response"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// hgConfigureLegacyIMCleanup 只在隔离 debug 显式开启；私有附件回收不得复用旧上传、审核或新媒体清理身份。
func hgConfigureLegacyIMCleanup() (*HGSeaweedStore, error) {
	if os.Getenv("SERVER_ENV") != "debug" || os.Getenv("MLC_MEDIA_LEGACY_IM_CLEANUP") != "true" {
		return nil, nil
	}
	hgBucket := os.Getenv("MLC_IM_S3_BUCKET") // 以 IM 既有受信配置确认桶，不从记录或请求提取。
	hgKey := os.Getenv("MLC_MEDIA_LEGACY_IM_CLEANUP_ACCESS_KEY")
	hgSecret := os.Getenv("MLC_MEDIA_LEGACY_IM_CLEANUP_SECRET_KEY")
	if os.Getenv("MLC_IM_REALTIME_ENABLED") != "true" || os.Getenv("MLC_IM_MEDIA_ENABLED") != "true" ||
		hgBucket == "" || hgBucket == os.Getenv("MLC_MEDIA_S3_BUCKET") ||
		hgKey == "" || hgSecret == "" || hgKey == os.Getenv("MLC_IM_S3_ACCESS_KEY") ||
		hgKey == os.Getenv("MLC_IM_REVIEW_S3_ACCESS_KEY") || hgKey == os.Getenv("MLC_MEDIA_S3_ACCESS_KEY") ||
		hgKey == os.Getenv("MLC_MEDIA_CLEANUP_S3_ACCESS_KEY") || hgKey == os.Getenv("MLC_MEDIA_READ_S3_ACCESS_KEY") {
		return nil, errors.New("旧 IM 清理要求启用 IM 媒体及独立私有桶和清理身份")
	}
	return HGNewSeaweedStore(os.Getenv("MLC_IM_S3_ENDPOINT"), os.Getenv("MLC_IM_S3_REGION"), hgBucket, hgKey, hgSecret)
}

// hgAdminLegacyIMDelete 只回收已撤销的本人附件，不提供预览、下载、会话修改或跨账号删除。
func (h *HGHandler) hgAdminLegacyIMDelete(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	hgActor, hgOK := h.hgUser(w, r)
	if !hgOK {
		return
	}
	var hgReq struct {
		ID string `json:"id"` // 列表中的 32 位大写十六进制附件 ID。
	}
	hgDecoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	hgDecoder.DisallowUnknownFields()
	if hgDecoder.Decode(&hgReq) != nil || hgDecoder.Decode(new(any)) != io.EOF {
		hgFail(w, r, HGErrInvalid)
		return
	}
	hgCtx, hgCancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer hgCancel()
	if hgErr := h.service.hgDeleteLegacyIM(hgCtx, hgActor, hgReq.ID); hgErr != nil {
		if errors.Is(hgErr, hgLegacyIMUnavailable) {
			HGResponse.HGFailStatus(w, r, http.StatusServiceUnavailable, HGResponse.ServiceUnavailable)
		} else {
			hgAdminActionFail(w, r, hgErr)
		}
		return
	}
	HGResponse.SuccessResult(w, r, map[string]string{"source": "legacy_im", "id": hgReq.ID, "status": "deleted"})
}

var hgLegacyIMUnavailable = errors.New("未确认旧 IM 原文件已清理") // 失败时保留附件登记，允许同一 ID 重试。

// hgDeleteLegacyIM 对已撤销且无消息引用的附件清理两个确定键，失败只留登记不恢复可读状态。
func (s *HGService) hgDeleteLegacyIM(hgCtx context.Context, hgActor, hgRawID string) error {
	hgID, hgErr := hex.DecodeString(hgRawID)
	if hgActor == "" || hgErr != nil || len(hgID) != 16 || strings.ToUpper(hex.EncodeToString(hgID)) != hgRawID {
		return HGErrInvalid
	}
	if s == nil || s.hgLegacyIMCleanup == nil {
		return hgLegacyIMUnavailable
	}
	hgPutKey, hgReadKey, hgErr := s.hgAuditLegacyIMRequest(hgCtx, hgActor, hgRawID, hgID)
	if hgErr != nil {
		return hgErr
	}
	if hgErr = s.hgLegacyIMCleanup.hgPurgeOriginals(hgCtx, []string{hgPutKey, hgReadKey}); hgErr != nil {
		return hgLegacyIMUnavailable
	}
	hgTx, hgErr := s.db.BeginTx(hgCtx, nil)
	if hgErr != nil {
		return hgErr
	}
	defer hgTx.Rollback()
	if hgErr = hgLegacyCleanupOne(hgTx.ExecContext(hgCtx, SQL.HGMediaLegacyIMCleanupFinishSQL, hgID, hgActor, hgPutKey, hgReadKey)); hgErr != nil {
		return hgErr
	}
	if hgErr = hgAuditLegacyCleanup(hgCtx, hgTx, hgActor, "legacy_im", hgRawID, "media.legacy_im.deleted"); hgErr != nil {
		return hgErr
	}
	return hgTx.Commit()
}

// hgAuditLegacyIMRequest 锁定已撤销记录，核对命名后写审计；提交后不再具备挂接或再次审核的状态。
func (s *HGService) hgAuditLegacyIMRequest(hgCtx context.Context, hgActor, hgRawID string, hgID []byte) (string, string, error) {
	hgTx, hgErr := s.db.BeginTx(hgCtx, nil)
	if hgErr != nil {
		return "", "", hgErr
	}
	defer hgTx.Rollback()
	var hgPutKey, hgReadKey string // 服务端生成的隔离/封存对象键，仅内部使用。
	if hgErr = hgTx.QueryRowContext(hgCtx, SQL.HGMediaLegacyIMCleanupLockSQL, hgID, hgActor).Scan(&hgPutKey, &hgReadKey); hgErr != nil {
		if errors.Is(hgErr, sql.ErrNoRows) {
			return "", "", HGErrConflict
		}
		return "", "", hgErr
	}
	hgSuffix := hex.EncodeToString(hgID)
	if hgPutKey != "quarantine/"+hgSuffix || hgReadKey != "sealed/"+hgSuffix {
		return "", "", HGErrConflict
	}
	if hgErr = hgAuditLegacyCleanup(hgCtx, hgTx, hgActor, "legacy_im", hgRawID, "media.legacy_im.delete_requested"); hgErr != nil {
		return "", "", hgErr
	}
	return hgPutKey, hgReadKey, hgTx.Commit()
}
