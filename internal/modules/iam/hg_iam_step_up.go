package iam

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"

	user "MLC_GO/internal/modules/user/service"
	q "MLC_GO/internal/pkg/mysql/queries"
	util "MLC_GO/internal/pkg/utils"
	"MLC_GO/internal/response/hgerrors"
)

// HGWithOwnStepUp 复核当前会话的登录密码及本人已启用 MFA；验证码与受保护的本地变更同事务消费。
// apply 只执行同库 SQL，并自行校验具体业务权限，不在事务中调用外部依赖。
func (s *HGService) HGWithOwnStepUp(ctx context.Context, actor, password, otp, action string, apply func(*sql.Tx) error) error {
	generation, ok := user.HGSessionGenerationFromContext(ctx)
	if !ok || !hgValidText(actor, 64) || !hgValidText(action, 64) || len(password) == 0 || len(password) > 256 || len(otp) != 6 || apply == nil {
		return hgerrors.New(hgerrors.HGCommonInvalidParam)
	}
	if err := s.hgLimitMFA(ctx, actor); err != nil {
		return hgStepUpError(err)
	}
	var hash, salt sql.NullString
	err := s.repo.db.QueryRowContext(ctx, q.HGSelectIAMPassword, actor).Scan(&hash, &salt)
	if errors.Is(err, sql.ErrNoRows) {
		return hgerrors.New(hgerrors.HGCommonForbidden)
	}
	if err != nil {
		return err
	}
	if !hash.Valid || !salt.Valid || subtle.ConstantTimeCompare([]byte(util.HashPassword(password, salt.String)), []byte(hash.String)) != 1 {
		return hgerrors.New(hgerrors.HGCommonForbidden)
	}
	tx, err := s.repo.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	currentHash, currentSalt, err := hgLockRecoveryAccount(ctx, tx, actor, generation)
	if errors.Is(err, hgErrRecoveryChanged) || errors.Is(err, sql.ErrNoRows) || err == nil && (currentHash != hash || currentSalt != salt) {
		return hgerrors.New(hgerrors.HGCommonForbidden)
	}
	if err != nil {
		return err
	}
	if err = s.hgConsumeMFATx(ctx, tx, actor, otp); err != nil {
		return hgStepUpError(err)
	}
	if err = apply(tx); err != nil {
		return err
	}
	if err = hgAudit(ctx, tx, actor, action, "user", actor, "", nil); err != nil {
		return err
	}
	return tx.Commit()
}

func hgStepUpError(err error) error {
	switch {
	case errors.Is(err, ErrHGMFANotEnrolled):
		return hgerrors.Wrap(hgerrors.HGAuthMFANotEnrolled, err)
	case errors.Is(err, ErrHGMFANotEnabled):
		return hgerrors.Wrap(hgerrors.HGAuthMFANotEnabled, err)
	case errors.Is(err, ErrHGMFACodeInvalid):
		return hgerrors.Wrap(hgerrors.HGAuthMFACodeInvalid, err)
	case errors.Is(err, ErrHGMFACodeUsed):
		return hgerrors.Wrap(hgerrors.HGAuthMFACodeUsed, err)
	case errors.Is(err, ErrHGMFARateLimited):
		return hgerrors.Wrap(hgerrors.HGCommonRateLimited, err)
	case errors.Is(err, ErrHGMFAKeyUnavailable), errors.Is(err, ErrHGMFAUnavailable):
		return hgerrors.Wrap(hgerrors.HGCommonUnavailable, err)
	default:
		return err
	}
}
