package iam

import (
	SQLQueriesPackage "MLC_GO/internal/pkg/mysql/queries"
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
)

// HGScopeManagementItem 是管理列表协议；旧候选列表仍只返回 id/name。
type HGScopeManagementItem struct {
	ID        string `json:"id"`        // 业务作用域 ID；旧组织或商城候选按原来源返回。
	Name      string `json:"name"`      // 仅供展示；旧资源可能未填写名称。
	ScopeType string `json:"scopeType"` // 六类业务类型之一，或只读的 shop/org。
	Status    int    `json:"status"`    // 资源自身状态：1 启用、0 已停用，不代表作用域类型状态。
	Source    string `json:"source"`    // business 业务实体、legacy 旧 IAM 登记、merchant 已审核商城商家。
}

type hgScopeManagementGroup struct {
	scopeType string // 段内固定类型，命中原有类型分页索引。
	status    int    // 段内固定状态，旧来源仅包含状态 1。
	source    string // 段内固定权威来源；旧店铺与商城可共享 ID，来源仍不同。
}

var hgScopeManagementGroups = func() []hgScopeManagementGroup {
	groups := make([]hgScopeManagementGroup, 0, 15)
	for _, scopeType := range []string{"creator", "organization", "environment", "crawler_project", "content_channel", "region"} {
		groups = append(groups, hgScopeManagementGroup{scopeType, 1, "business"}, hgScopeManagementGroup{scopeType, 0, "business"})
	}
	return append(groups, hgScopeManagementGroup{"shop", 1, "legacy"}, hgScopeManagementGroup{"shop", 1, "merchant"}, hgScopeManagementGroup{"org", 1, "legacy"})
}()

func (g hgScopeManagementGroup) key() string {
	return g.scopeType + "." + g.source + "." + strconv.Itoa(g.status)
}

type hgScopeManagementRow struct {
	hgItem  HGScopeManagementItem // 当前行对外投影，不包含用户、创建者或申请明细。
	hgAfter string                // 当前段主键；业务/商家用十进制，旧组织用原字符串。
}

// HGListScopeManagement 按来源分段游标分页，允许跨所有类型查看，不改变授权候选协议或权限。
// 默认 20、最多 50 条；最坏依次探查 15 个索引段，整体限时，不计算总数或跨表大排序。
func (s *HGService) HGListScopeManagement(ctx context.Context, actor, scopeType, status, cursor string, limit int) ([]HGScopeManagementItem, string, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := s.hgCanRegisterScopeResource(ctx, actor); err != nil {
		return nil, "", false, err
	}
	if (scopeType != "" && scopeType != "shop" && scopeType != "org" && !hgRegisteredScopeType(scopeType)) ||
		(status != "" && status != "0" && status != "1") {
		return nil, "", false, ErrHGInvalid
	}
	if limit <= 0 {
		limit = 20
	}
	limit = min(limit, 50)
	groups := make([]hgScopeManagementGroup, 0, len(hgScopeManagementGroups))
	for _, group := range hgScopeManagementGroups {
		if (scopeType == "" || group.scopeType == scopeType) && (status == "" || strconv.Itoa(group.status) == status) {
			groups = append(groups, group)
		}
	}
	start, after, err := hgParseScopeManagementCursor(groups, cursor)
	if err != nil {
		return nil, "", false, err
	}
	items := make([]HGScopeManagementItem, 0, limit)
	next := ""
	for _, group := range groups[start:] {
		rows, err := s.hgScopeManagementRows(ctx, group, after, limit-len(items)+1)
		if err != nil {
			return nil, "", false, err
		}
		for _, row := range rows {
			if len(items) == limit {
				return items, next, true, nil // 探测可能来自下一段；续页仍从本页实际末行之后开始。
			}
			items = append(items, row.hgItem)
			next = group.key() + ":" + row.hgAfter
		}
		after = ""
	}
	return items, "", false, nil
}

func hgParseScopeManagementCursor(groups []hgScopeManagementGroup, cursor string) (int, string, error) {
	if cursor == "" {
		return 0, "", nil
	}
	key, after, ok := strings.Cut(cursor, ":")
	if !ok || len(key) > 64 || !hgValidText(after, 64) {
		return 0, "", ErrHGInvalid
	}
	for index, group := range groups {
		if key != group.key() {
			continue
		}
		if group.source != "legacy" {
			if id, err := strconv.ParseUint(after, 10, 64); err != nil || id == 0 {
				return 0, "", ErrHGInvalid
			}
		}
		return index, after, nil
	}
	return 0, "", ErrHGInvalid
}

func (s *HGService) hgScopeManagementRows(ctx context.Context, group hgScopeManagementGroup, after string, limit int) ([]hgScopeManagementRow, error) {
	var query string
	var args []any
	switch group.source {
	case "legacy":
		query, args = SQLQueriesPackage.HGSelectIAMScopeOrgsFirst, []any{group.scopeType, limit}
		if after != "" {
			query, args = SQLQueriesPackage.HGSelectIAMScopeOrgsAfter, []any{group.scopeType, after, limit}
		}
	case "merchant", "business":
		var afterID uint64
		if after != "" {
			afterID, _ = strconv.ParseUint(after, 10, 64) // 分页解析已验证数值；跨到下一段从头查。
		}
		if group.source == "merchant" {
			query, args = SQLQueriesPackage.HGSelectIAMScopeShopsFirst, []any{limit}
			if afterID != 0 {
				query, args = SQLQueriesPackage.HGSelectIAMScopeShopsAfter, []any{afterID, limit}
			}
		} else {
			query, args = SQLQueriesPackage.HGSelectManagedBusinessScopesFirst, []any{group.scopeType, group.status, limit}
			if afterID != 0 {
				query, args = SQLQueriesPackage.HGSelectManagedBusinessScopesAfter, []any{group.scopeType, group.status, afterID, limit}
			}
		}
	default:
		return nil, ErrHGInvalid
	}
	rows, err := s.repo.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]hgScopeManagementRow, 0, limit)
	for rows.Next() {
		item := HGScopeManagementItem{ScopeType: group.scopeType, Status: group.status, Source: group.source}
		var id uint64
		if group.source == "legacy" {
			err = rows.Scan(&item.ID, &item.Name)
		} else {
			err = rows.Scan(&id, &item.ID, &item.Name)
		}
		if err != nil {
			return nil, err
		}
		key := item.ID
		if group.source != "legacy" {
			key = strconv.FormatUint(id, 10)
		}
		items = append(items, hgScopeManagementRow{hgItem: item, hgAfter: key})
	}
	return items, rows.Err()
}

// HGBusinessScopeDetail 是编辑回填协议，仅用于六类真实业务资源；敏感所有者标识仅对本人返回。
type HGBusinessScopeDetail struct {
	ID             string `json:"id"`             // 创建后不可变的业务 ID，与授权 scopeId 对应。
	ScopeType      string `json:"scopeType"`      // 创建后不可变的六类业务编码。
	Name           string `json:"name"`           // 当前名称，可作为更新时的并发校验值。
	Status         int    `json:"status"`         // 1 启用可改名、0 停用仅用于查看。
	OwnerUserID    string `json:"ownerUserId"`    // 仅 creator 本人可见；其他情况为空，不提供转移入口。
	Code           string `json:"code"`           // 环境/区域的稳定编码；其余类型为空。
	OrganizationID string `json:"organizationId"` // 项目或频道已有归属；未关联或不适用时为空。
}

// HGBusinessScopeUpdate 是名称编辑协议；不包含状态、归属或业务编码字段。
type HGBusinessScopeUpdate struct {
	ScopeType    string `json:"scopeType"`    // 六类业务作用域，须和 scopeId 一起定位记录。
	ScopeID      string `json:"scopeId"`      // 原资源 ID，不替换或重新生成。
	Name         string `json:"name"`         // 新名称，去首尾空格后 1–128 字符。
	ExpectedName string `json:"expectedName"` // 最近一次详情的原名，拒绝覆盖其它管理员的更改。
}

// HGGetBusinessScope 读取管理表单需要的权威字段，不以候选下拉框的快照回填。
func (s *HGService) HGGetBusinessScope(ctx context.Context, actor, scopeType, scopeID string) (HGBusinessScopeDetail, error) {
	if err := s.hgCanRegisterScopeResource(ctx, actor); err != nil {
		return HGBusinessScopeDetail{}, err
	}
	query, _ := hgBusinessScopeManagementQueries(scopeType)
	if query == "" || !hgValidText(scopeID, 64) {
		return HGBusinessScopeDetail{}, ErrHGInvalid
	}
	item := HGBusinessScopeDetail{ID: scopeID, ScopeType: scopeType}
	err := s.repo.db.QueryRowContext(ctx, query, scopeType, scopeID).
		Scan(&item.Name, &item.Status, &item.OwnerUserID, &item.Code, &item.OrganizationID)
	if errors.Is(err, sql.ErrNoRows) {
		return HGBusinessScopeDetail{}, ErrHGNotFound
	}
	if err != nil {
		return HGBusinessScopeDetail{}, err
	}
	if item.OwnerUserID != actor {
		item.OwnerUserID = ""
	}
	return item, nil
}

// HGUpdateBusinessScope 原子更新一条业务实体及其 IAM 显示名；不触发权限版本变化。
// 锁序与停用兼容（IAM 资源在业务行之前），不改变所有权、授权绑定和停用规则。
func (s *HGService) HGUpdateBusinessScope(ctx context.Context, actor, requestID string, req HGBusinessScopeUpdate) error {
	if err := s.hgCanRegisterScopeResource(ctx, actor); err != nil {
		return err
	}
	req.Name = strings.TrimSpace(req.Name)
	_, query := hgBusinessScopeManagementQueries(req.ScopeType)
	if query == "" || !hgValidText(req.ScopeID, 64) || !hgValidText(requestID, 64) ||
		!hgValidText(req.Name, 128) || !hgValidText(req.ExpectedName, 128) {
		return ErrHGInvalid
	}
	tx, err := s.repo.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var current string
	var status int
	err = tx.QueryRowContext(ctx, SQLQueriesPackage.HGSelectManagedScopeNameForUpdate, req.ScopeType, req.ScopeID).Scan(&current, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrHGNotFound
	}
	if err != nil {
		return err
	}
	if status != 1 || current != req.ExpectedName {
		return ErrHGConflict
	}
	if current == req.Name {
		return nil // 同一名称无需写入或新增审计。
	}
	result, err := tx.ExecContext(ctx, query, req.Name, req.ScopeID, current)
	if err = hgRequireScopeRenameRow(result, err); err != nil {
		return err
	}
	result, err = tx.ExecContext(ctx, SQLQueriesPackage.HGRenameIAMBusinessScope, req.Name, req.ScopeType, req.ScopeID)
	if err = hgRequireScopeRenameRow(result, err); err != nil {
		return err
	}
	if err = hgAudit(ctx, tx, actor, "iam.business_scope.update", req.ScopeType, req.ScopeID, requestID, map[string]any{"scopeType": req.ScopeType}); err != nil {
		return err
	}
	return tx.Commit()
}

func hgRequireScopeRenameRow(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrHGConflict
	}
	return nil
}

// hgBusinessScopeManagementQueries 只从受支持类型映射到静态 SQL，不接受动态表名。
func hgBusinessScopeManagementQueries(scopeType string) (string, string) {
	switch scopeType {
	case "creator":
		return SQLQueriesPackage.HGSelectCreatorScopeDetail, SQLQueriesPackage.HGRenameCreatorScope
	case "organization":
		return SQLQueriesPackage.HGSelectOrganizationScopeDetail, SQLQueriesPackage.HGRenameOrganizationScope
	case "environment":
		return SQLQueriesPackage.HGSelectEnvironmentScopeDetail, SQLQueriesPackage.HGRenameEnvironmentScope
	case "crawler_project":
		return SQLQueriesPackage.HGSelectProjectScopeDetail, SQLQueriesPackage.HGRenameProjectScope
	case "content_channel":
		return SQLQueriesPackage.HGSelectChannelScopeDetail, SQLQueriesPackage.HGRenameChannelScope
	case "region":
		return SQLQueriesPackage.HGSelectRegionScopeDetail, SQLQueriesPackage.HGRenameRegionScope
	default:
		return "", ""
	}
}
