package commerce

import (
	q "MLC_GO/internal/pkg/mysql/queries"
	hgpermission "MLC_GO/internal/pkg/permission"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
)

// HGTemplateCategoryNode 是编辑器面包屑协议，只包含启用类目路径。
type HGTemplateCategoryNode struct {
	ID   string `json:"categoryId"` // 类目稳定 ID，从根节点到当前类目。
	Name string `json:"name"`       // 平台登记的显示名称。
}

// HGTemplateEditor 是一次一致读取的编辑视图。最新草稿不参与公开模板推导。
type HGTemplateEditor struct {
	Path                 []HGTemplateCategoryNode `json:"path"`                 // 最多五级，末项是操作对象。
	Latest               HGCategoryTemplate       `json:"latest"`               // 可编辑版本及并发锁；可能本身已发布。
	Published            *HGCategoryTemplate      `json:"published"`            // 商家实际使用的当前配置；未启用该类型时为 null。
	PublishedFingerprint string                   `json:"publishedFingerprint"` // 线上快照 SHA-256，发布时随差异确认回传。
	Inherited            []HGAttributeDefinition  `json:"inherited"`            // 上级发布规则的合成结果；本层覆盖或排除前。
}

// HGTemplateConfigIssue 提供给编辑器定位字段；不含底层 SQL 或字典请求错误。
type HGTemplateConfigIssue struct {
	AttributeID string `json:"attributeId,omitempty"` // 本层公共属性 ID；整个模板的规则错误时为空。
	Field       string `json:"field"`                 // 稳定表单控件键。
	Message     string `json:"message"`               // 可向运维展示的校验说明。
}

type hgTemplateConfigError struct {
	issue HGTemplateConfigIssue // 读取式编译失败时用于定位。
}

func (e *hgTemplateConfigError) Error() string { return e.issue.Message }
func (e *hgTemplateConfigError) Unwrap() error { return ErrHGTemplateInvalid }

func hgTemplateIssue(id, field, message string) error {
	return &hgTemplateConfigError{issue: HGTemplateConfigIssue{AttributeID: id, Field: field, Message: message}}
}

// HGReadTemplateEditor 按类目主键取得草稿、线上基线及祖先属性。只读事务避免发布时读取到半旧结果。
func (s *HGService) HGReadTemplateEditor(ctx context.Context, actor, category, kind string) (HGTemplateEditor, error) {
	if err := s.hgAttributeAccess(ctx, actor, hgpermission.HGMallTemplateRead); err != nil {
		return HGTemplateEditor{}, err
	}
	if !hgID(category) || category == hgMallCoinCategoryID || !hgProductType(kind) {
		return HGTemplateEditor{}, ErrHGTemplateInvalid
	}
	tx, err := s.repo.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return HGTemplateEditor{}, err
	}
	defer tx.Rollback()
	path, err := hgReadTemplateEditorPath(ctx, tx, category)
	if err != nil {
		return HGTemplateEditor{}, err
	}
	latest, err := hgReadTemplate(ctx, tx, category, kind, 0, true)
	if err != nil {
		return HGTemplateEditor{}, err
	}
	layers, err := hgReadTemplateLayers(ctx, tx, category, kind, true)
	if err != nil {
		return HGTemplateEditor{}, err
	}
	published, err := hgEditorPublished(hgResolveEffectiveTemplate(ctx, tx, category, kind, layers))
	if err != nil {
		return HGTemplateEditor{}, err
	}
	fingerprint, err := hgPublishedTemplateFingerprint(published)
	if err != nil {
		return HGTemplateEditor{}, err
	}
	result := HGTemplateEditor{Path: path, Latest: latest, Published: published, PublishedFingerprint: fingerprint}
	if len(layers) > 0 && layers[len(layers)-1].category == category {
		layers = layers[:len(layers)-1]
	}
	result.Inherited, err = hgEffectiveTemplateAttributes(layers)
	return result, err
}

func hgReadEditorPublished(ctx context.Context, db hgAttributeQuerier, category, kind string) (*HGCategoryTemplate, error) {
	return hgEditorPublished(hgReadEffectiveTemplate(ctx, db, category, kind))
}

func hgEditorPublished(published HGCategoryTemplate, err error) (*HGCategoryTemplate, error) {
	if errors.Is(err, ErrHGTemplateInvalid) {
		return nil, nil // 尚未启用或上级变更后暂不可用；仍允许编辑修复。
	}
	if err != nil {
		return nil, err
	}
	return &published, nil
}

func hgPublishedTemplateFingerprint(published *HGCategoryTemplate) (string, error) {
	raw, err := json.Marshal(published) // nil 也是确定的基线，用于首次发布。
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:]), nil
}

func hgReadTemplateEditorPath(ctx context.Context, tx *sql.Tx, category string) ([]HGTemplateCategoryNode, error) {
	rows, err := tx.QueryContext(ctx, q.HGCommerceTemplateEditorPathSQL, category)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	path := make([]HGTemplateCategoryNode, 0, hgMaxCategoryDepth)
	for rows.Next() {
		var item HGTemplateCategoryNode
		if err = rows.Scan(&item.ID, &item.Name); err != nil {
			return nil, err
		}
		path = append(path, item)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(path) == 0 || path[len(path)-1].ID != category {
		return nil, sql.ErrNoRows
	}
	return path, nil
}

func hgTemplateRevisionMatches(latest HGCategoryTemplate, input HGTemplateWrite) bool {
	if latest.Version != input.ExpectedVersion {
		return false
	}
	if input.ExpectedRevision == nil {
		return latest.Published || latest.DraftRevision == 0 // 旧客户端无法覆盖或发布受新修订保护的工作稿。
	}
	return latest.DraftRevision == *input.ExpectedRevision
}

// hgSaveTemplateDraft 由原类目事务持锁调用。仅未发布当前草稿可被同版更新。
func hgSaveTemplateDraft(ctx context.Context, tx *sql.Tx, actor string, input HGTemplateWrite, latest HGCategoryTemplate) (HGCategoryTemplate, error) {
	if input.RestoreFromVersion != 0 {
		var source uint32
		if err := tx.QueryRowContext(ctx, q.HGCommerceTemplateRestoreSourceSQL, input.CategoryID, input.ProductType, input.RestoreFromVersion).Scan(&source); err != nil {
			return HGCategoryTemplate{}, err
		}
	}
	compiled, err := hgCompileTemplateWrite(ctx, tx, input, latest, true)
	if err != nil {
		return HGCategoryTemplate{}, err
	}
	attributes, err := json.Marshal(compiled)
	if err != nil {
		return HGCategoryTemplate{}, err
	}
	var rules []byte
	if input.Rules != nil {
		rules, err = json.Marshal(input.Rules)
		if err != nil {
			return HGCategoryTemplate{}, err
		}
	}
	if latest.Published || latest.Version == 0 || input.RestoreFromVersion != 0 {
		latest.Version, err = hgNextCategoryTemplateVersion(ctx, tx, input.CategoryID, input.ProductType, latest.Version)
		if err != nil {
			return HGCategoryTemplate{}, err
		}
		_, err = tx.ExecContext(ctx, q.HGCommerceTemplateDraftInsertSQL, input.CategoryID, input.ProductType, latest.Version, attributes, actor, rules)
		latest.DraftRevision = 1
	} else {
		if latest.DraftRevision == math.MaxUint32 {
			return HGCategoryTemplate{}, ErrHGTemplateChanged
		}
		err = hgExactlyOne(tx.ExecContext(ctx, q.HGCommerceTemplateDraftUpdateSQL, attributes, rules,
			input.CategoryID, input.ProductType, latest.Version, latest.DraftRevision))
		latest.DraftRevision++
	}
	if err != nil {
		return HGCategoryTemplate{}, err
	}
	latest.Published = false
	latest.Rules, latest.Attributes = input.Rules, compiled
	latest.hgApplyTemplateConfig(input.Rules)
	return latest, hgWriteTemplateUsage(ctx, tx, latest)
}
