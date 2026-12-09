package repository

import (
	SQL "MLC_GO/internal/pkg/mysql/queries"
	HGUpload "MLC_GO/internal/pkg/upload"
	"context"
	"database/sql"
	"errors"
)

// HGSaveUploadedAvatar 原子提交新头像、上传归属及旧原件任务。仅首次登记以后的原件可自动回收。
// 返回值 hgDiscardNew 仅在确认未提交时为真；提交结果不明时不能删除可能已作为头像的新文件。
func (r *UserRepo) HGSaveUploadedAvatar(hgCtx context.Context, hgUserID, hgURL, hgName, hgScope string) (hgDiscardNew bool, hgErr error) {
	if !HGUpload.HGAvatarFileNameValid(hgName) || len(hgScope) != 64 {
		return false, errors.New("头像上传归属定位不合法")
	}
	hgCtx, hgCancel := context.WithTimeout(hgCtx, userRepoQueryTimeout)
	defer hgCancel()
	hgTx, hgErr := r.BeginTx(hgCtx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if hgErr != nil {
		return true, hgErr
	}
	defer hgTx.Rollback()
	var hgUserPK uint64 // 锁住权威用户行，跨进程并发上传也只能依次提交。
	if hgErr = hgTx.QueryRowContext(hgCtx, SQL.HGUserAvatarLockSQL, hgUserID).Scan(&hgUserPK); hgErr != nil {
		return true, hgErr
	}
	var hgOldName, hgOldScope string // 只取成功上传过的归属，不读取任意资料 URL 当作删文件依据。
	hgErr = hgTx.QueryRowContext(hgCtx, SQL.HGUserUploadedAvatarSQL, hgUserID).Scan(&hgOldName, &hgOldScope)
	switch {
	case errors.Is(hgErr, sql.ErrNoRows):
		_, hgErr = hgTx.ExecContext(hgCtx, SQL.HGUserAvatarInsertSQL, hgUserID, hgName, hgScope)
	case hgErr != nil:
		return true, hgErr
	case hgOldName == hgName:
		return false, errors.New("新旧头像使用了相同文件名")
	default:
		if _, hgErr = hgTx.ExecContext(hgCtx, SQL.HGUserAvatarReplaceSQL, hgName, hgScope, hgUserID); hgErr != nil {
			return true, hgErr
		}
		if HGUpload.HGAvatarFileNameValid(hgOldName) && len(hgOldScope) == 64 {
			_, hgErr = hgTx.ExecContext(hgCtx, SQL.HGAvatarRetireQueueSQL, hgOldName, hgUserID, hgOldScope, HGUpload.HGAvatarUploadDir+"/"+hgOldName)
		}
	}
	if hgErr != nil {
		return true, hgErr
	}
	if _, hgErr = hgTx.ExecContext(hgCtx, SQL.HGUserAvatarSaveSQL, hgURL, hgUserPK); hgErr != nil {
		return true, hgErr
	}
	return false, hgTx.Commit()
}
