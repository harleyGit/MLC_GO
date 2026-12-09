package media

import (
	SQL "MLC_GO/internal/pkg/mysql/queries"
	HGUpload "MLC_GO/internal/pkg/upload"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
)

const (
	hgRemovalNew    = "new"            // 隔离上传媒体；其会话和引用不跟随资产硬删除。
	hgRemovalIM     = "legacy_im"      // 旧私有聊天附件；不复用新媒体清理身份。
	hgRemovalAvatar = "retired_avatar" // 头像上传事务产生的原件回收任务，不是盘点操作来源。
	hgRemovalRecord = "record"         // 先删权威资产登记，且只能在撤销窗口结束后处理。
	hgRemovalFile   = "file"           // 资产登记已不在，原件还待回收；外部 I/O 只能在此阶段进行。
)

type hgRemovalTarget struct {
	source string // 受接口或上传事务限制的来源，不是表名入参。
	id     string // 该来源的规范资源 ID；已登记头像用唯一文件名。
	actor  string // 申请人或头像上传者；旧资源必须与原上传者匹配。
	scope  string // 绑定原存储配置；仅用于领取与位置复核。
	key    string // 经核验的第一个对象键，不接受请求传入。
	second string // 私有资产的封存对象键，单文件任务为空。
}

type hgRemovalJob struct {
	hgRemovalTarget          // 落库的单项资产与对象快照。
	jobID           uint64   // 任务主键，用于有界更新。
	phase           string   // record 或 file；已提交推进才允许文件 I/O。
	attempts        int      // 当前领取前的本阶段次数，退避计算用。
	lease           [16]byte // 本轮租约，防止过期领取者提交。
}

// hgRemovalScope 只保存非凭据配置的摘要；桶或端点变更时不得把旧任务交给新的存储。
func (s *HGSeaweedStore) hgRemovalScope(hgUse, hgOrigin string) string {
	hgOptions := s.client.Options()
	hgDigest := sha256.Sum256([]byte(hgUse + "\x00" + *hgOptions.BaseEndpoint + "\x00" + s.bucket + "\x00" + hgOrigin))
	return hex.EncodeToString(hgDigest[:])
}

func (s *HGService) hgClaimRemoval(hgCtx context.Context) (hgRemovalJob, error) {
	hgScopes := []string{s.hgLocalRemovalScope, s.hgNewRemovalScope, s.hgIMRemovalScope} // 依次轮询启用的存储，避免一个来源挤占。
	if s.hgLegacyImages != nil && s.hgLegacyImages.scope != s.hgLocalRemovalScope {
		hgScopes = append(hgScopes, s.hgLegacyImages.scope)
	}
	hgTx, hgErr := s.db.BeginTx(hgCtx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if hgErr != nil {
		return hgRemovalJob{}, hgErr
	}
	defer hgTx.Rollback()
	hgStart := s.hgRemovalCursor.Add(1) - 1
	var hgJob hgRemovalJob
	for hgIndex := range len(hgScopes) {
		hgScope := hgScopes[(int(hgStart%uint32(len(hgScopes)))+hgIndex)%len(hgScopes)]
		if hgScope == "" {
			continue
		}
		hgErr = hgTx.QueryRowContext(hgCtx, SQL.HGMediaRemovalClaimSQL, hgScope).Scan(
			&hgJob.jobID, &hgJob.source, &hgJob.id, &hgJob.actor, &hgJob.key, &hgJob.second, &hgJob.phase, &hgJob.attempts)
		if errors.Is(hgErr, sql.ErrNoRows) {
			continue
		}
		if hgErr != nil {
			return hgRemovalJob{}, hgErr
		}
		hgJob.scope = hgScope
		if _, hgErr = rand.Read(hgJob.lease[:]); hgErr != nil {
			return hgRemovalJob{}, hgErr
		}
		if hgErr = hgAdminUndoExec(hgCtx, hgTx, 1, SQL.HGMediaRemovalLeaseSQL, hgJob.lease[:], hgJob.jobID); hgErr != nil {
			return hgRemovalJob{}, hgErr
		}
		return hgJob, hgTx.Commit()
	}
	return hgRemovalJob{}, sql.ErrNoRows
}

// hgRunRemovalOnce 每轮最多领取一项。删登记与文件分开提交，进程退出或存储故障时保留可重试阶段。
func (s *HGService) hgRunRemovalOnce(hgCtx context.Context) error {
	hgJob, hgErr := s.hgClaimRemoval(hgCtx)
	if errors.Is(hgErr, sql.ErrNoRows) {
		return nil
	}
	if hgErr != nil {
		return hgErr
	}
	if !s.hgValidRemoval(hgJob) {
		hgErr = HGErrConflict
	} else if hgJob.phase == hgRemovalRecord {
		hgErr = s.hgRemoveAssetRecord(hgCtx, hgJob)
	} else if hgJob.phase == hgRemovalFile {
		hgErr = s.hgRemoveOriginal(hgCtx, hgJob)
		if hgErr == nil {
			hgErr = s.hgFinishRemoval(hgCtx, hgJob)
		}
	}
	if hgErr == nil {
		return nil
	}
	hgBackoff := min(30*(hgJob.attempts+1), 3600) // 重试有上限间隔但不丢任务；上下文超时可由租约超时恢复。
	_, hgRetryErr := s.db.ExecContext(hgCtx, SQL.HGMediaRemovalRetrySQL, hgBackoff, hgJob.jobID, hgJob.lease[:])
	return errors.Join(hgErr, hgRetryErr)
}

// hgFinishRemoval 确认原件删除并记录管理审计；结果无人领取或写入失败时复用原任务重试。
func (s *HGService) hgFinishRemoval(hgCtx context.Context, hgJob hgRemovalJob) error {
	if hgJob.source == hgRemovalAvatar {
		hgResult, hgErr := s.db.ExecContext(hgCtx, SQL.HGMediaRemovalFileDoneSQL, hgJob.jobID, hgJob.lease[:])
		return hgRequireRows(hgResult, hgErr, 1)
	}
	hgTx, hgErr := s.db.BeginTx(hgCtx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if hgErr != nil {
		return hgErr
	}
	defer hgTx.Rollback()
	if hgErr = hgAdminUndoExec(hgCtx, hgTx, 1, SQL.HGMediaRemovalFileDoneSQL, hgJob.jobID, hgJob.lease[:]); hgErr != nil {
		return hgErr
	}
	if hgJob.source == hgRemovalNew {
		hgErr = hgAuditAdminDelete(hgCtx, hgTx, hgJob.actor, hgJob.id, "media.asset.delete.completed", `{"status":"deleted"}`)
	} else {
		hgAction := "media.legacy_image.deleted"
		if hgJob.source == hgRemovalIM {
			hgAction = "media.legacy_im.deleted"
		}
		hgErr = hgAuditLegacyCleanup(hgCtx, hgTx, hgJob.actor, hgJob.source, hgJob.id, hgAction)
	}
	if hgErr != nil {
		return hgErr
	}
	return hgTx.Commit()
}

// hgValidRemoval 在登记和物理删除前都校验来源、存储和受控对象键；不信任队列表中的任意路径。
func (s *HGService) hgValidRemoval(hgJob hgRemovalJob) bool {
	if hgJob.phase != hgRemovalRecord && hgJob.phase != hgRemovalFile {
		return false
	}
	switch hgJob.source {
	case hgRemovalNew:
		return s.sealed != nil && hgJob.scope == s.hgNewRemovalScope && hgCanonicalAssetID(hgJob.id) &&
			hgRemovalPairValid(strings.ReplaceAll(hgJob.id, "-", ""), hgJob.key, hgJob.second)
	case hgRemovalIM:
		hgID, hgErr := hgLegacyIMID(hgJob.id)
		return s.hgLegacyIMCleanup != nil && hgJob.scope == s.hgIMRemovalScope && hgErr == nil &&
			hgRemovalPairValid(hex.EncodeToString(hgID), hgJob.key, hgJob.second)
	case hgRemovalAvatar:
		return hgJob.phase == hgRemovalFile && hgJob.scope == s.hgLocalRemovalScope &&
			HGUpload.HGAvatarFileNameValid(hgJob.id) && hgJob.key == HGUpload.HGAvatarUploadDir+"/"+hgJob.id && hgJob.second == ""
	default:
		hgSpec, _, hgErr := hgLegacyImageID(hgJob.source, hgJob.id)
		if hgErr != nil || s.hgLegacyImages == nil || s.hgLegacyImages.scope != hgJob.scope || hgJob.second != "" {
			return false
		}
		_, hgValid := hgLegacyImageFileName(hgSpec.dir, hgJob.key)
		return hgValid
	}
}

func hgRemovalPairValid(hgSuffix, hgPutKey, hgSealedKey string) bool {
	return hgPutKey == "quarantine/"+hgSuffix && hgSealedKey == "sealed/"+hgSuffix
}

func (s *HGService) hgRemoveAssetRecord(hgCtx context.Context, hgJob hgRemovalJob) error {
	hgTx, hgErr := s.db.BeginTx(hgCtx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if hgErr != nil {
		return hgErr
	}
	defer hgTx.Rollback()
	switch hgJob.source {
	case hgRemovalNew:
		// 会话 → 资源 → 任务，与上传、引用及原后台任务的锁顺序一致。
		if hgErr = hgAdminUndoExec(hgCtx, hgTx, 1, SQL.HGMediaRemovalCloseSessionSQL, hgJob.id, hgJob.key); hgErr == nil {
			hgErr = hgAdminUndoExec(hgCtx, hgTx, 1, SQL.HGMediaRemovalDeleteAssetSQL, hgJob.id, s.bucket, hgJob.key, hgJob.second)
		}
	case hgRemovalIM:
		hgID, _ := hgLegacyIMID(hgJob.id) // 领取后已验证格式和存储。
		hgErr = hgAdminUndoExec(hgCtx, hgTx, 1, SQL.HGMediaLegacyIMCleanupRemoveSQL, hgID, hgJob.actor, hgJob.key, hgJob.second)
	default:
		hgSpec, hgID, _ := hgLegacyImageID(hgJob.source, hgJob.id)
		hgErr = hgAdminUndoExec(hgCtx, hgTx, 1, hgSpec.remove, hgID, hgJob.actor, hgJob.key, s.hgLegacyImages.origin+hgJob.key)
	}
	if hgErr != nil {
		return hgErr
	}
	if hgErr = hgAdminUndoExec(hgCtx, hgTx, 1, SQL.HGMediaRemovalRecordDoneSQL, hgJob.jobID, hgJob.lease[:]); hgErr != nil {
		return hgErr
	}
	return hgTx.Commit()
}

func (s *HGService) hgRemoveOriginal(hgCtx context.Context, hgJob hgRemovalJob) error {
	switch hgJob.source {
	case hgRemovalNew:
		if hgErr := s.sealed.HGDelete(hgCtx, hgJob.key); hgErr != nil {
			return hgErr
		}
		return s.sealed.HGDelete(hgCtx, hgJob.second)
	case hgRemovalIM:
		return s.hgLegacyIMCleanup.hgPurgeOriginals(hgCtx, []string{hgJob.key, hgJob.second})
	case hgRemovalAvatar:
		var hgInUse bool // 不能删除被重新选作本人头像的旧地址，也不能删除仍有上传登记的任何文件。
		hgURL := "/uploads/" + hgJob.key
		if hgErr := s.db.QueryRowContext(hgCtx, SQL.HGAvatarRetiredInUseSQL, hgJob.id, hgJob.actor, hgURL, HGUpload.DefaultConfig().BaseURL+hgURL).
			Scan(&hgInUse); hgErr != nil {
			return hgErr
		}
		if hgInUse {
			return HGErrConflict
		}
		return HGUpload.HGRemoveLocalUploadFile(HGUpload.DefaultUploadDir, HGUpload.HGAvatarUploadDir, hgJob.id)
	default:
		hgSpec := hgLegacyImageSources[hgJob.source]
		if s.hgLegacyImages.remote != nil {
			return s.hgLegacyImages.remote.hgPurgeOriginals(hgCtx, []string{hgJob.key})
		}
		return hgRemoveLegacyLocalImage(HGUpload.DefaultUploadDir, hgSpec.dir, hgJob.key)
	}
}
