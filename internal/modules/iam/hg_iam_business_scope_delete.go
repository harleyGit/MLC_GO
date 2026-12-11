package iam

import (
	SQLQueriesPackage "MLC_GO/internal/pkg/mysql/queries"
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

// HGDeleteBusinessScope 永久删除单条已停用、无历史绑定且未被业务引用的权威资源。
// 单事务保留防重放凭据和审计；按原类型、ID 重试已删除项不重复写入。
func (s *HGService) HGDeleteBusinessScope(ctx context.Context, actor, requestID, scopeType, scopeID string) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := s.hgCanRegisterScopeResource(ctx, actor); err != nil {
		return err
	}
	// 仅接受创建接口签发的规范 32 位小写十六进制 ID；旧记录不进入删除流程。
	hgDeleteSQL, hgReferenceQueries := hgBusinessScopeDeleteQueries(scopeType)
	if hgDeleteSQL == "" || !hgValidText(requestID, 64) || len(scopeID) != 32 || strings.ToLower(scopeID) != scopeID {
		return ErrHGInvalid
	}
	if _, err := hex.DecodeString(scopeID); err != nil {
		return ErrHGInvalid
	}
	// 任何引用（包括停用或撤销项）都算依赖。索引锁定读在提交前保护引用范围。
	tx, err := s.repo.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var hgTypeStatus int // 字典是否启用不影响清理；这里只锁定类型以保持与停用相同的锁序。
	err = tx.QueryRowContext(ctx, SQLQueriesPackage.HGSelectIAMScopeTypeForUpdate, scopeType).Scan(&hgTypeStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrHGNotFound
	}
	if err != nil {
		return err
	}
	hgDeletionKey := scopeType + ":" + scopeID // 原类型与 ID 唯一组合；仅用于内部防重放记录。
	var hgStatus, hgVerified int               // IAM 状态必须为 0、权威标记必须为 1。
	var hgCreator, hgCreateRequest string      // 原创建唯一键，即使资源删除也不能让旧创建请求重新生效。
	err = tx.QueryRowContext(ctx, SQLQueriesPackage.HGSelectBusinessScopeForDelete, scopeType, scopeID).
		Scan(&hgStatus, &hgVerified, &hgCreator, &hgCreateRequest)
	if errors.Is(err, sql.ErrNoRows) {
		var hgDeleted int
		err = tx.QueryRowContext(ctx, SQLQueriesPackage.HGSelectBusinessScopeDeletion, hgDeletionKey).Scan(&hgDeleted)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrHGNotFound
		}
		return err
	}
	if err != nil {
		return err
	}
	if hgVerified != 1 {
		return ErrHGNotFound
	}
	if hgStatus != 0 {
		return ErrHGConflict
	}
	if err = hgCheckBusinessScopeReference(ctx, tx, SQLQueriesPackage.HGSelectBusinessScopeBinding, scopeType, scopeID); err != nil {
		return err
	}
	for _, hgQuery := range hgReferenceQueries {
		if err = hgCheckBusinessScopeReference(ctx, tx, hgQuery, scopeID); err != nil {
			return err
		}
	}
	if err = hgDeleteOneScopeRow(ctx, tx, hgDeleteSQL, scopeID); err != nil {
		return err
	}
	if err = hgDeleteOneScopeRow(ctx, tx, SQLQueriesPackage.HGDeleteIAMBusinessScope, scopeType, scopeID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, SQLQueriesPackage.HGInsertBusinessScopeDeletion, hgDeletionKey, hgCreator, hgCreateRequest); err != nil {
		return err
	}
	if err = hgBumpRevision(ctx, tx); err != nil {
		return err
	}
	if err = hgAudit(ctx, tx, actor, "iam.business_scope.delete", scopeType, scopeID, requestID, nil); err != nil {
		return err
	}
	return tx.Commit()
}

// hgCheckBusinessScopeReference 仅在已确认没有引用时放行；查询异常不视同于空结果。
func hgCheckBusinessScopeReference(ctx context.Context, tx *sql.Tx, hgQuery string, hgArgs ...any) error {
	var hgReference int
	err := tx.QueryRowContext(ctx, hgQuery, hgArgs...).Scan(&hgReference)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return ErrHGConflict
}

// hgDeleteOneScopeRow 要求精确删除一行；两份记录状态不一致时整个事务回滚。
func hgDeleteOneScopeRow(ctx context.Context, tx *sql.Tx, hgQuery string, hgArgs ...any) error {
	hgResult, err := tx.ExecContext(ctx, hgQuery, hgArgs...)
	if err != nil {
		return err
	}
	hgRows, err := hgResult.RowsAffected()
	if err != nil {
		return err
	}
	if hgRows != 1 {
		return ErrHGConflict
	}
	return nil
}

// hgBusinessScopeDeleteQueries 仅从六类权威实体中选表；返回业务删除和已登记的反向引用检查。
func hgBusinessScopeDeleteQueries(scopeType string) (string, []string) {
	switch scopeType {
	case "creator":
		return SQLQueriesPackage.HGDeleteCreatorSpace, []string{SQLQueriesPackage.HGSelectSubmissionByCreator}
	case "organization":
		return SQLQueriesPackage.HGDeleteBusinessOrganization, []string{
			SQLQueriesPackage.HGSelectOrganizationMember,
			SQLQueriesPackage.HGSelectProjectByOrganization,
			SQLQueriesPackage.HGSelectChannelByOrganization,
		}
	case "environment":
		return SQLQueriesPackage.HGDeleteOperationEnvironment, nil
	case "crawler_project":
		return SQLQueriesPackage.HGDeleteCrawlerProject, []string{SQLQueriesPackage.HGSelectTaskByProject}
	case "content_channel":
		return SQLQueriesPackage.HGDeleteContentChannel, []string{SQLQueriesPackage.HGSelectSubmissionByChannel}
	case "region":
		return SQLQueriesPackage.HGDeleteBusinessRegion, []string{SQLQueriesPackage.HGSelectMerchantByRegion}
	default:
		return "", nil
	}
}
