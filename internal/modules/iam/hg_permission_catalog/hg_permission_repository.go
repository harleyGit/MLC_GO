package permissioncatalog

import (
	SQLQueriesPackage "MLC_GO/internal/pkg/mysql/queries"
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/go-sql-driver/mysql"
)

func hgScanPermission(hgRow interface{ Scan(...any) error }) (HGPermission, error) {
	var hgID, hgVersion uint64
	var hgCode, hgDescription, hgExample string
	var hgManaged, hgInUse bool
	hgErr := hgRow.Scan(&hgID, &hgCode, &hgDescription, &hgExample, &hgManaged, &hgVersion, &hgInUse)
	if errors.Is(hgErr, sql.ErrNoRows) {
		return HGPermission{}, ErrHGNotFound
	}
	if hgErr != nil {
		return HGPermission{}, hgErr
	}
	return HGPermission{
		ID: hgID, Version: hgVersion, Code: hgCode, Description: hgDescription, Example: hgExample,
		Custom: hgManaged && hgAllowsCustomCode(hgCode), InUse: hgInUse,
	}, nil
}

// HGList 返回有界的只读目录页，按编码、说明或示例做字面包含匹配；不向调用方返回部分失败结果。
func HGList(hgCtx context.Context, hgDB *sql.DB, hgKeyword string, hgCursor uint64, hgLimit int) ([]HGPermission, bool, error) {
	hgKeyword = strings.TrimSpace(hgKeyword)
	if hgLimit == 0 {
		hgLimit = hgPageDefault
	}
	if hgLimit < 1 || hgLimit > hgPageMax || !hgValidLength(hgKeyword, hgSearchLimit) {
		return nil, false, ErrHGInvalid
	}
	hgQuery := SQLQueriesPackage.HGSelectIAMCatalogFirst
	hgArgs := []any{hgLimit + 1}
	if hgCursor > 0 {
		hgQuery, hgArgs = SQLQueriesPackage.HGSelectIAMCatalogAfter, []any{hgCursor, hgLimit + 1}
	}
	if hgKeyword != "" {
		hgPattern := "%" + hgLikeLiteral.Replace(hgKeyword) + "%"
		hgQuery, hgArgs = SQLQueriesPackage.HGSearchIAMCatalogFirst, []any{hgPattern, hgPattern, hgPattern, hgLimit + 1}
		if hgCursor > 0 {
			hgQuery, hgArgs = SQLQueriesPackage.HGSearchIAMCatalogAfter, []any{hgCursor, hgPattern, hgPattern, hgPattern, hgLimit + 1}
		}
	}
	hgRows, hgErr := hgDB.QueryContext(hgCtx, hgQuery, hgArgs...)
	if hgErr != nil {
		return nil, false, hgErr
	}
	defer hgRows.Close()
	hgItems := make([]HGPermission, 0, hgLimit+1)
	for hgRows.Next() {
		hgItem, hgScanErr := hgScanPermission(hgRows)
		if hgScanErr != nil {
			return nil, false, hgScanErr
		}
		hgItems = append(hgItems, hgItem)
	}
	if hgErr = hgRows.Err(); hgErr != nil {
		return nil, false, hgErr
	}
	hgMore := len(hgItems) > hgLimit
	if hgMore {
		hgItems = hgItems[:hgLimit]
	}
	return hgItems, hgMore, nil
}

// HGDetail 根据稳定主键读取编辑回填，不依赖前端缓存或目录编码。
func HGDetail(hgCtx context.Context, hgDB *sql.DB, hgID uint64) (HGPermission, error) {
	return hgScanPermission(hgDB.QueryRowContext(hgCtx, SQLQueriesPackage.HGSelectIAMCatalogItem, hgID))
}

// HGCreate 登记自定义编码；调用方须在同一已鉴权事务中追加审计后再提交，不创建任何角色授权。
func HGCreate(hgCtx context.Context, hgTx *sql.Tx, hgCommand HGMutation) (HGPermission, error) {
	hgCommand.Code = strings.TrimSpace(hgCommand.Code)
	if hgCommand.ID != 0 || hgCommand.Version != 0 || !hgAllowsCustomCode(hgCommand.Code) || !hgCommand.hgNormalizeText() {
		return HGPermission{}, ErrHGInvalid
	}
	var hgRevision uint64
	if hgErr := hgTx.QueryRowContext(hgCtx, SQLQueriesPackage.HGLockIAMCatalogCapacity).Scan(&hgRevision); hgErr != nil {
		return HGPermission{}, hgErr
	}
	var hgCount int
	if hgErr := hgTx.QueryRowContext(hgCtx, SQLQueriesPackage.HGCountIAMCatalogUpToLimit, HGLegacyPickerLimit).Scan(&hgCount); hgErr != nil {
		return HGPermission{}, hgErr
	}
	if hgCount >= HGLegacyPickerLimit {
		return HGPermission{}, ErrHGCapacity
	}
	hgResult, hgErr := hgTx.ExecContext(hgCtx, SQLQueriesPackage.HGInsertIAMCatalogItem, hgCommand.Code, hgCommand.Description, hgCommand.Example)
	if hgErr != nil {
		var hgMySQLErr *mysql.MySQLError
		if errors.As(hgErr, &hgMySQLErr) && hgMySQLErr.Number == 1062 {
			return HGPermission{}, ErrHGDuplicate
		}
		return HGPermission{}, hgErr
	}
	hgID, hgErr := hgResult.LastInsertId()
	if hgErr != nil {
		return HGPermission{}, hgErr
	}
	return HGPermission{ID: uint64(hgID), Version: 1, Code: hgCommand.Code, Description: hgCommand.Description, Example: hgCommand.Example, Custom: true}, nil
}

func hgLockCurrent(hgCtx context.Context, hgTx *sql.Tx, hgCommand HGMutation) (HGPermission, error) {
	if hgCommand.ID == 0 || hgCommand.Version == 0 || hgCommand.Code != "" {
		return HGPermission{}, ErrHGInvalid
	}
	hgItem, hgErr := hgScanPermission(hgTx.QueryRowContext(hgCtx, SQLQueriesPackage.HGLockIAMCatalogItem, hgCommand.ID))
	if hgErr == nil && hgItem.Version != hgCommand.Version {
		return HGPermission{}, ErrHGStale
	}
	return hgItem, hgErr
}

func hgCheckChanged(hgResult sql.Result, hgErr error) error {
	if hgErr != nil {
		return hgErr
	}
	hgRows, hgErr := hgResult.RowsAffected()
	if hgErr == nil && hgRows != 1 {
		return ErrHGStale
	}
	return hgErr
}

// HGUpdate 仅修改说明和示例，并以读取时的目录版本防止覆盖另一位管理员的更改。
func HGUpdate(hgCtx context.Context, hgTx *sql.Tx, hgCommand HGMutation) (HGPermission, error) {
	if !hgCommand.hgNormalizeText() {
		return HGPermission{}, ErrHGInvalid
	}
	hgItem, hgErr := hgLockCurrent(hgCtx, hgTx, hgCommand)
	if hgErr != nil {
		return HGPermission{}, hgErr
	}
	if hgErr = hgCheckChanged(hgTx.ExecContext(hgCtx, SQLQueriesPackage.HGUpdateIAMCatalogItem, hgCommand.Description, hgCommand.Example, hgItem.ID, hgItem.Version)); hgErr != nil {
		return HGPermission{}, hgErr
	}
	hgItem.Description, hgItem.Example = hgCommand.Description, hgCommand.Example
	hgItem.Version++
	return hgItem, nil
}

// HGDelete 只删除未被引用的自定义项，引用检查与删除间的竞态由 InnoDB 外键收口。
func HGDelete(hgCtx context.Context, hgTx *sql.Tx, hgCommand HGMutation) (HGPermission, error) {
	if hgCommand.Description != "" || hgCommand.Example != "" {
		return HGPermission{}, ErrHGInvalid
	}
	hgItem, hgErr := hgLockCurrent(hgCtx, hgTx, hgCommand)
	if hgErr != nil {
		return HGPermission{}, hgErr
	}
	if !hgItem.Custom {
		return HGPermission{}, ErrHGProtected
	}
	if hgItem.InUse {
		return HGPermission{}, ErrHGInUse
	}
	hgErr = hgCheckChanged(hgTx.ExecContext(hgCtx, SQLQueriesPackage.HGDeleteIAMCatalogItem, hgItem.ID, hgItem.Version))
	var hgMySQLErr *mysql.MySQLError
	if errors.As(hgErr, &hgMySQLErr) && hgMySQLErr.Number == 1451 {
		return HGPermission{}, ErrHGInUse
	}
	return hgItem, hgErr
}
