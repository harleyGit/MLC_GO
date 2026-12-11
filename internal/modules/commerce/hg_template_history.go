package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	hgpermission "MLC_GO/internal/pkg/permission"
	"context"
	"database/sql"
	"math"
	"time"
)

// HGTemplateRevision 展示运维版本历史；属性明细按同一版本点查。
type HGTemplateRevision struct {
	Version     uint32     `json:"templateVersion"`       // 类目及商品类型下稳定版本号。
	Published   bool       `json:"published"`             // true 包含仍可用于历史商品的旧发布版本。
	CreatedAt   time.Time  `json:"createdAt"`             // UTC 草稿创建时间。
	PublishedAt *time.Time `json:"publishedAt,omitempty"` // UTC 发布时间；草稿为空。
}

// HGTemplateHistoryPage 按版本倒序列出模板。
type HGTemplateHistoryPage struct {
	List       []HGTemplateRevision `json:"list"`       // 最多 20 项版本摘要。
	NextBefore uint32               `json:"nextBefore"` // 有后续时取末行版本；0 表示无后续。
}

// HGTemplateHistory 仅供平台读取，范围固定类目与商品类型。
func (s *HGService) HGTemplateHistory(ctx context.Context, actor, category, kind string, before uint32) (HGTemplateHistoryPage, error) {
	if err := s.hgAttributeAccess(ctx, actor, hgpermission.HGMallTemplateRead); err != nil {
		return HGTemplateHistoryPage{}, err
	}
	if !hgID(category) || category == hgMallCoinCategoryID || !hgProductType(kind) {
		return HGTemplateHistoryPage{}, ErrHGTemplateInvalid
	}
	if err := s.repo.db.QueryRowContext(ctx, q.HGCommerceTemplateCategorySQL, category).Scan(&category); err != nil {
		return HGTemplateHistoryPage{}, err
	}
	limit := uint64(before)
	if before == 0 {
		limit = uint64(math.MaxUint32) + 1
	}
	rows, err := s.repo.db.QueryContext(ctx, q.HGCommerceTemplateHistorySQL, category, kind, limit)
	if err != nil {
		return HGTemplateHistoryPage{}, err
	}
	defer rows.Close()
	out := HGTemplateHistoryPage{List: make([]HGTemplateRevision, 0, 20)}
	for rows.Next() {
		if len(out.List) == 20 {
			out.NextBefore = out.List[19].Version
			break
		}
		var revision HGTemplateRevision
		if err = rows.Scan(&revision.Version, &revision.Published, &revision.CreatedAt, &revision.PublishedAt); err != nil {
			return HGTemplateHistoryPage{}, err
		}
		out.List = append(out.List, revision)
	}
	return out, rows.Err()
}

// HGValidateTemplatePreview 编译只读预览；保存及发布仍各自校验版本和字典。
func (s *HGService) HGValidateTemplatePreview(ctx context.Context, actor string, req HGTemplateWrite) (HGCategoryTemplate, error) {
	if err := s.hgAttributeAccess(ctx, actor, hgpermission.HGMallTemplateValidate); err != nil {
		return HGCategoryTemplate{}, err
	}
	if !hgID(req.CategoryID) || req.CategoryID == hgMallCoinCategoryID || !hgProductType(req.ProductType) ||
		(req.Rules != nil && len(req.Attributes) != 0) || req.ExpectedPublishedFingerprint != "" {
		return HGCategoryTemplate{}, ErrHGTemplateInvalid
	}
	tx, err := s.repo.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return HGCategoryTemplate{}, err
	}
	defer tx.Rollback()
	var id string
	if err = tx.QueryRowContext(ctx, q.HGCommerceTemplateCategorySQL, req.CategoryID).Scan(&id); err != nil {
		return HGCategoryTemplate{}, err
	}
	latest, err := hgReadTemplate(ctx, tx, id, req.ProductType, 0, true)
	if err != nil {
		return latest, err
	}
	if !hgTemplateRevisionMatches(latest, req) {
		return latest, ErrHGTemplateChanged
	}
	attrs, err := hgCompileTemplateWrite(ctx, tx, req, latest, false)
	latest.Attributes, latest.Rules = attrs, req.Rules
	latest.hgApplyTemplateConfig(req.Rules)
	return latest, err
}
